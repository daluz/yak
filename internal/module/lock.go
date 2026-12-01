package module

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"

	"github.com/daluz/yak/internal/semver"
)

// LockFile is the name of the file, beside yak.pkg, that pins the
// repositories a package's remote dependencies are vendored from. The vendor
// directory holds one of the same name, recording what was vendored.
const LockFile = "yak.lock"

// LockEntry pins one repository at the tag of a version: a git repository
// at the tag's commit, or an OCI repository at its manifest digest, with a
// hash of the files vendored from it.
type LockEntry struct {
	Source  string `yaml:"source"`
	Version string `yaml:"version"`
	Commit  string `yaml:"commit,omitempty"`
	Digest  string `yaml:"digest,omitempty"`
	Hash    string `yaml:"hash"`
}

// Allows reports whether the version the entry pins meets spec.
func (e LockEntry) Allows(spec string) bool {
	v, ok := semver.Parse(e.Version)
	k, _, kok := semver.ParseConstraint(spec)
	return ok && kok && k.Allows(v)
}

// Lock is a parsed lock file.
type Lock struct {
	// Packages is keyed by the repository's Source.Key.
	Packages map[string]LockEntry `yaml:"packages"`
}

// ReadLock reads the lock file at path, which is empty when there is none.
func ReadLock(path string) (map[string]LockEntry, error) {
	src, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]LockEntry{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	var lock Lock
	dec := yaml.NewDecoder(bytes.NewReader(src))
	dec.KnownFields(true)
	if err := dec.Decode(&lock); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if lock.Packages == nil {
		lock.Packages = map[string]LockEntry{}
	}
	return lock.Packages, nil
}

// checkVendored reports an error unless the vendor directory vendor holds
// src as the yak.lock beside it pins it, at a version that meets spec, the
// version target is written with.
func checkVendored(vendor string, src Source, spec, target string) error {
	root := filepath.Dir(vendor)
	pinned, err := ReadLock(filepath.Join(root, LockFile))
	if err != nil {
		return err
	}
	p, ok := pinned[src.Key]
	if !ok || p.Source != src.Repo || !p.Allows(spec) {
		return fmt.Errorf("%s pins no %s at %s; run yak sync", filepath.Join(root, LockFile), target, spec)
	}
	have, err := ReadLock(filepath.Join(vendor, LockFile))
	if err != nil {
		return err
	}
	if have[src.Key] != p {
		return fmt.Errorf("%s does not hold %s as %s pins it; run yak sync",
			filepath.Join(root, VendorDir), src.Key, filepath.Join(root, LockFile))
	}
	return nil
}
