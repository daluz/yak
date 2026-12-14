// Package deps manages the dependencies of a package: it edits the
// dependencies of its yak.pkg, fetches the remote packages they name into
// its vendor directory, and pins what it fetched in its yak.lock.
//
// Vendoring is flat: the root package vendors every remote package it
// reaches, its own dependencies' included, once, under the key of the
// repository it comes from, at the highest version tag that meets every
// version spec its dependents ask of it.
package deps

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/daluz/yak/internal/module"
	"github.com/daluz/yak/internal/semver"
)

// Options configure Sync, and the sync that Add and Remove run.
type Options struct {
	// Update names dependencies of the root package whose versions are
	// resolved again rather than read from yak.lock.
	Update []string
	// UpdateAll resolves the version of every dependency again.
	UpdateAll bool
	// Log receives a line for every repository fetched.
	Log io.Writer
	// PlainHTTP talks to OCI registries over HTTP rather than HTTPS.
	PlainHTTP bool
}

// Sync vendors every remote package that pkg depends on, directly or
// through another, as yak.lock pins it, and rewrites yak.lock.
func Sync(pkg *module.Package, opts Options) error {
	s, err := newSyncer(pkg, opts)
	if err != nil {
		return err
	}
	defer s.close()
	return s.sync(pkg)
}

// Add adds source, a path or a remote package, to the dependencies of pkg
// under name, or else under the name the dependency's own yak.pkg gives it,
// and syncs pkg. A remote package takes the versions version accepts, or
// else those compatible with its highest release.
func Add(pkg *module.Package, source, name, version string, opts Options) error {
	if !module.IsRemote(source) {
		if version != "" {
			return fmt.Errorf("the local path %s has no version; leave --version out", source)
		}
		abs, err := filepath.Abs(source)
		if err != nil {
			return err
		}
		if _, err := os.Stat(abs); err != nil {
			return fmt.Errorf("%s does not exist", source)
		}
		if name, err = dependencyName(abs, source, name); err != nil {
			return err
		}
		root, err := filepath.Abs(pkg.Root())
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, abs)
		if err != nil {
			return err
		}
		updated, content, err := addDependency(pkg, name, filepath.ToSlash(rel), "")
		if err != nil {
			return err
		}
		if err := Sync(updated, opts); err != nil {
			return err
		}
		return os.WriteFile(pkg.Path, content, 0o644)
	}
	src, err := module.ParseSource(source)
	if err != nil {
		return err
	}
	if src.Ref != "" {
		return fmt.Errorf("%s names %q; leave it out of the source and give --version", source, src.Ref)
	}
	s, err := newSyncer(pkg, opts)
	if err != nil {
		return err
	}
	defer s.close()
	if version == "" {
		if version, err = s.latest(src); err != nil {
			return err
		}
	} else if _, bad, ok := semver.ParseConstraint(version); !ok {
		return fmt.Errorf("--version: cannot read %q in %q", bad, version)
	}
	if err := s.vendor(src, version, pkg.Path); err != nil {
		return err
	}
	dir := filepath.Join(s.vendorPath(src.Key), filepath.FromSlash(src.Dir))
	name, err = dependencyName(dir, source, name)
	var updated *module.Package
	var content []byte
	if err == nil {
		updated, content, err = addDependency(pkg, name, source, version)
	}
	if err != nil {
		if _, kept := s.locked[src.Key]; !kept {
			os.RemoveAll(s.vendorPath(src.Key))
		}
		return err
	}
	if err := s.sync(updated); err != nil {
		return err
	}
	return os.WriteFile(pkg.Path, content, 0o644)
}

// Remove removes the dependency name from pkg, and syncs pkg, so that what
// only it brought in leaves the vendor directory.
func Remove(pkg *module.Package, name string, opts Options) error {
	if _, ok := pkg.Dependencies[name]; !ok {
		return fmt.Errorf("%s has no dependency %q", pkg.Path, name)
	}
	updated, content, err := editDependencies(pkg, func(deps *yaml.Node) {
		deps.Content = slices.DeleteFunc(deps.Content, func(entry *yaml.Node) bool {
			for i := 0; i+1 < len(entry.Content); i += 2 {
				if entry.Content[i].Value == "name" {
					return entry.Content[i+1].Value == name
				}
			}
			return false
		})
	})
	if err != nil {
		return err
	}
	if err := Sync(updated, opts); err != nil {
		return err
	}
	return os.WriteFile(pkg.Path, content, 0o644)
}

// Fetch writes the remote package src names beneath dir and syncs it, and
// answers the directory that holds it.
func Fetch(src module.Source, dir string, opts Options) (string, error) {
	clone := filepath.Join(dir, "repository")
	if src.OCI && src.Ref == "" {
		return "", fmt.Errorf("oci://%s names no tag or digest; write oci://REGISTRY/REPOSITORY:TAG", src.Repo)
	}
	if src.OCI {
		if _, err := pull(src, src.Ref, opts.PlainHTTP, clone); err != nil {
			return "", err
		}
	} else if _, err := checkout(src, src.Ref, clone); err != nil {
		return "", err
	}
	root := filepath.Join(clone, filepath.FromSlash(src.Dir))
	pkg, err := module.ReadPackage(root)
	if err != nil || pkg == nil {
		return root, err
	}
	return root, Sync(pkg, opts)
}

type syncer struct {
	root   string
	locked map[string]module.LockEntry
	// update holds the keys of the repositories whose versions are resolved
	// again; all resolves every one again.
	update map[string]bool
	all    bool
	// fresh keeps versions resolved during this sync and the requirements
	// that justified each choice, separate from the original lock.
	fresh map[string]selection
	// done holds the repositories vendored so far, by key, and wants the
	// version specs asked of each.
	done      map[string]module.LockEntry
	wants     map[string][]want
	log       io.Writer
	tmp       string
	plainHTTP bool
}

func newSyncer(pkg *module.Package, opts Options) (*syncer, error) {
	locked, err := module.ReadLock(filepath.Join(pkg.Root(), module.LockFile))
	if err != nil {
		return nil, err
	}
	s := &syncer{
		root:      pkg.Root(),
		locked:    locked,
		update:    map[string]bool{},
		all:       opts.UpdateAll,
		fresh:     map[string]selection{},
		done:      map[string]module.LockEntry{},
		wants:     map[string][]want{},
		log:       opts.Log,
		plainHTTP: opts.PlainHTTP,
	}
	if s.log == nil {
		s.log = io.Discard
	}
	for _, name := range opts.Update {
		target, ok := pkg.Dependencies[name]
		if !ok {
			return nil, fmt.Errorf("%s has no dependency %q", pkg.Path, name)
		}
		if !module.IsRemote(target) {
			return nil, fmt.Errorf("%q is the local path %s, which has nothing to update", name, target)
		}
		src, err := module.ParseSource(target)
		if err != nil {
			return nil, err
		}
		s.update[src.Key] = true
	}
	if s.tmp, err = os.MkdirTemp("", "yak-sync-"); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *syncer) close() { os.RemoveAll(s.tmp) }

func (s *syncer) vendorPath(key string) string {
	return filepath.Join(s.root, module.VendorDir, filepath.FromSlash(key))
}

// A want is a version spec that the yak.pkg at from asks of a repository.
type want struct{ spec, from string }

type selection struct {
	entry module.LockEntry
	wants []want
}

// errReselect stops a pass of sync that reached a spec the version it
// vendored a repository at does not meet.
var errReselect = errors.New("reselect")

// sync vendors what pkg depends on, then what that depends on in turn,
// prunes the vendor directory and writes yak.lock. After a version changes,
// walk again from the root: only the selected packages contribute specs.
func (s *syncer) sync(pkg *module.Package) error {
	var seen []map[string]selection
	for {
		err := s.walk(pkg)
		if err != nil && !errors.Is(err, errReselect) {
			return err
		}
		if err == nil && !s.dropStaleSelections() {
			break
		}
		for _, prev := range seen {
			if maps.EqualFunc(prev, s.fresh, func(a, b selection) bool {
				return a.entry == b.entry && slices.Equal(a.wants, b.wants)
			}) {
				return errors.New("dependency versions do not converge")
			}
		}
		seen = append(seen, maps.Clone(s.fresh))
		clear(s.done)
		clear(s.wants)
	}
	if err := prune(filepath.Join(s.root, module.VendorDir), s.done); err != nil {
		return err
	}
	return writeLock(filepath.Join(s.root, module.LockFile), s.done)
}

// A discarded package may have ruled out a higher version or the original
// pin, even if the current version still fits.
func (s *syncer) dropStaleSelections() bool {
	retry := false
	for key := range s.done {
		for _, w := range s.fresh[key].wants {
			if !slices.Contains(s.wants[key], w) {
				delete(s.fresh, key)
				retry = true
				break
			}
		}
	}
	return retry
}

// walk vendors what pkg depends on, then what that depends on in turn. A
// local package beneath the root is walked as well, since its imports find
// the root's vendor directory; one outside the root vendors its own.
func (s *syncer) walk(pkg *module.Package) error {
	root, err := filepath.Abs(s.root)
	if err != nil {
		return err
	}
	queue := []*module.Package{pkg}
	seen := map[string]bool{root: true}
	for len(queue) > 0 {
		p := queue[0]
		queue = queue[1:]
		for _, name := range slices.Sorted(maps.Keys(p.Dependencies)) {
			target := p.Dependencies[name]
			dir, err := s.packageDir(p, name, target)
			if err != nil {
				return err
			}
			if dir == "" {
				continue
			}
			if dir, err = filepath.Abs(dir); err != nil {
				return err
			}
			if rel, err := filepath.Rel(root, dir); err != nil || !filepath.IsLocal(rel) || seen[dir] {
				continue
			}
			seen[dir] = true
			sub, err := module.ReadPackage(dir)
			if err != nil {
				return err
			}
			if sub == nil {
				if module.IsRemote(target) {
					return fmt.Errorf("%s depends on %s, which is not a package: it holds no %s", p.Path, target, module.PkgFile)
				}
				continue
			}
			queue = append(queue, sub)
		}
	}
	return nil
}

// packageDir vendors the dependency name of p when it is remote, and answers
// the directory its target names, or "" when the target is a module's file.
func (s *syncer) packageDir(p *module.Package, name, target string) (string, error) {
	if !module.IsRemote(target) {
		if strings.HasSuffix(target, module.Ext) || strings.HasSuffix(target, module.ExtLibrary) {
			return "", nil
		}
		if filepath.IsAbs(target) {
			return target, nil
		}
		return filepath.Join(p.Root(), filepath.FromSlash(target)), nil
	}
	src, err := module.ParseSource(target)
	if err != nil {
		return "", fmt.Errorf("%s: dependency %q: %w", p.Path, name, err)
	}
	if err := s.vendor(src, p.Versions[name], p.Path); err != nil {
		return "", err
	}
	dir := filepath.Join(s.vendorPath(src.Key), filepath.FromSlash(src.Dir))
	info, err := os.Stat(dir)
	if err != nil {
		return "", fmt.Errorf("%s depends on %s, but %s holds no %s", p.Path, target, src.Key, src.Dir)
	}
	if !info.IsDir() {
		return "", nil
	}
	return dir, nil
}

// vendor makes the vendor directory hold the repository src names, which the
// yak.pkg at from asks for at a version spec meets: at the commit or digest
// yak.lock pins, while its version meets every spec asked of the repository
// and is not being updated, and otherwise at the highest version that does.
func (s *syncer) vendor(src module.Source, spec, from string) error {
	if w := (want{spec, from}); !slices.Contains(s.wants[src.Key], w) {
		s.wants[src.Key] = append(s.wants[src.Key], w)
	}
	if e, ok := s.done[src.Key]; ok {
		if e.Source != src.Repo {
			return fmt.Errorf("%s depends on %s, but %s is vendored from %s; depend on one source of a repository",
				from, src.Repo, src.Key, e.Source)
		}
		if e.Allows(spec) {
			return nil
		}
		if err := s.fetch(src); err != nil {
			return err
		}
		return errReselect
	}
	for key := range s.done {
		if strings.HasPrefix(key, src.Key+"/") || strings.HasPrefix(src.Key, key+"/") {
			return fmt.Errorf("cannot vendor both %s and %s, as one would be inside the other", key, src.Key)
		}
	}
	return s.fetch(src)
}

func (s *syncer) fetch(src module.Source) error {
	dest := s.vendorPath(src.Key)
	e, pinned := s.locked[src.Key]
	if prev, ok := s.fresh[src.Key]; ok && prev.wants[0] == s.wants[src.Key][0] &&
		prev.entry.Source == src.Repo && s.meets(src.Key, prev.entry) {
		e, pinned = prev.entry, true
	} else {
		delete(s.fresh, src.Key)
		pinned = pinned && !s.all && !s.update[src.Key] && e.Source == src.Repo && s.meets(src.Key, e)
	}
	if pinned {
		if h, err := hashDir(dest); err == nil && h == e.Hash {
			s.done[src.Key] = e
			return nil
		}
	}
	got := module.LockEntry{Source: src.Repo, Version: e.Version}
	if !pinned {
		var err error
		if got.Version, err = s.resolve(src); err != nil {
			return err
		}
	}
	if err := os.RemoveAll(dest); err != nil {
		return err
	}
	var err error
	if src.OCI {
		ref := got.Version
		if pinned {
			ref = e.Digest
		}
		got.Digest, err = pull(src, ref, s.plainHTTP, dest)
	} else {
		rev := got.Version
		if pinned {
			rev = e.Commit
		}
		got.Commit, err = s.clone(src, rev, dest)
	}
	if err != nil {
		return err
	}
	if got.Hash, err = hashDir(dest); err != nil {
		return err
	}
	if pinned && got.Hash != e.Hash {
		return fmt.Errorf("%s at %s%s does not hold what %s pinned; run yak sync --update to accept it",
			src.Key, got.Commit, got.Digest, module.LockFile)
	}
	s.done[src.Key] = got
	if !pinned {
		s.fresh[src.Key] = selection{got, s.wants[src.Key]}
	}
	fmt.Fprintf(s.log, "vendored %s at %s (%s)\n", src.Key, got.Version, short(got.Commit+got.Digest))
	return nil
}

// meets reports whether the version e pins meets every spec asked of the
// repository key.
func (s *syncer) meets(key string, e module.LockEntry) bool {
	for _, w := range s.wants[key] {
		if !e.Allows(w.spec) {
			return false
		}
	}
	return true
}

// resolve answers the tag of the highest version of src that meets every
// spec asked of it.
func (s *syncer) resolve(src module.Source) (string, error) {
	tags, err := s.tags(src)
	if err != nil {
		return "", err
	}
	best := ""
	var top semver.Version
	for _, tag := range tags {
		v, ok := semver.Parse(tag)
		if !ok || !s.meets(src.Key, module.LockEntry{Version: tag}) {
			continue
		}
		if best == "" || semver.Compare(v, top) > 0 {
			best, top = tag, v
		}
	}
	if best == "" {
		asked := make([]string, len(s.wants[src.Key]))
		for i, w := range s.wants[src.Key] {
			asked[i] = fmt.Sprintf("%s (by %s)", w.spec, w.from)
		}
		return "", fmt.Errorf("%s has no version that meets %s", src.Key, strings.Join(asked, " and "))
	}
	return best, nil
}

// latest answers the spec of the versions compatible with the highest
// release of src.
func (s *syncer) latest(src module.Source) (string, error) {
	tags, err := s.tags(src)
	if err != nil {
		return "", err
	}
	var top *semver.Version
	for _, tag := range tags {
		if v, ok := semver.Parse(tag); ok && len(v.Pre) == 0 && (top == nil || semver.Compare(v, *top) > 0) {
			top = &v
		}
	}
	if top == nil {
		return "", fmt.Errorf("%s has no release tag, such as v1.0.0; give the versions it accepts with --version", src.Key)
	}
	return fmt.Sprintf("^%d.%d.%d", top.Major, top.Minor, top.Patch), nil
}

// tags answers the tags of the repository src names, sorted.
func (s *syncer) tags(src module.Source) ([]string, error) {
	var tags []string
	var err error
	if src.OCI {
		tags, err = ociTags(src, s.plainHTTP)
	} else {
		tags, err = gitTags(src)
	}
	slices.Sort(tags)
	return tags, err
}

// clone checks src out at rev, copies it to dest, and answers the commit.
func (s *syncer) clone(src module.Source, rev, dest string) (string, error) {
	clone := filepath.Join(s.tmp, filepath.FromSlash(src.Key))
	if err := os.RemoveAll(clone); err != nil {
		return "", err
	}
	commit, err := checkout(src, rev, clone)
	if err != nil {
		return "", err
	}
	if err := copyTree(clone, dest); err != nil {
		return "", fmt.Errorf("vendoring %s: %w", src.Key, err)
	}
	return commit, nil
}

// short abbreviates a commit or a digest.
func short(id string) string {
	if _, digest, ok := strings.Cut(id, ":"); ok {
		id = digest
	}
	return id[:min(12, len(id))]
}

// dependencyName checks that path, which source names, is a package or a
// module, and answers the name it is added under: name when one is given,
// and otherwise the name of the package or of the module's file.
func dependencyName(path, source, name string) (string, error) {
	derived := ""
	if base := filepath.Base(path); strings.HasSuffix(base, module.Ext) || strings.HasSuffix(base, module.ExtLibrary) {
		if _, err := os.Stat(path); err != nil {
			return "", fmt.Errorf("%s does not exist", source)
		}
		derived = strings.TrimSuffix(strings.TrimSuffix(base, module.ExtLibrary), module.Ext)
	} else {
		pkg, err := module.ReadPackage(path)
		if err != nil {
			return "", err
		}
		if pkg == nil {
			return "", fmt.Errorf("%s is not a package: it holds no %s", source, module.PkgFile)
		}
		derived = pkg.Name
	}
	if name != "" {
		return name, nil
	}
	if !module.IsName(derived) {
		return "", fmt.Errorf("%q cannot name a dependency; give it a name with --name", derived)
	}
	return derived, nil
}

// addDependency answers pkg, and the yak.pkg that describes it, with name
// added to its dependencies, at the versions version accepts unless it is
// "".
func addDependency(pkg *module.Package, name, source, version string) (*module.Package, []byte, error) {
	if _, ok := pkg.Dependencies[name]; ok {
		return nil, nil, fmt.Errorf("%s already has a dependency %q; remove it first, or add this one with --name", pkg.Path, name)
	}
	entry := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	field := func(key, value string) {
		entry.Content = append(entry.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value})
	}
	field("name", name)
	field("source", source)
	if version != "" {
		field("version", version)
	}
	return editDependencies(pkg, func(deps *yaml.Node) {
		deps.Style = 0
		deps.Content = append(deps.Content, entry)
	})
}

// editDependencies answers the yak.pkg of pkg as it reads after edit has
// changed its dependencies, keeping the rest of it as it was written,
// comments included, and the package it describes. The caller writes it.
func editDependencies(pkg *module.Package, edit func(deps *yaml.Node)) (*module.Package, []byte, error) {
	src, err := os.ReadFile(pkg.Path)
	if err != nil {
		return nil, nil, err
	}
	if _, err := module.ParsePackage(pkg.Path, src); err != nil {
		return nil, nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(src, &doc); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", pkg.Path, err)
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, nil, fmt.Errorf("%s does not hold a mapping", pkg.Path)
	}
	top := doc.Content[0]
	var deps *yaml.Node
	for i := 0; i+1 < len(top.Content); i += 2 {
		if top.Content[i].Value == "dependencies" {
			deps = top.Content[i+1]
		}
	}
	if deps == nil {
		deps = &yaml.Node{}
		top.Content = append(top.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "dependencies"}, deps)
	}
	if deps.Kind != yaml.SequenceNode {
		*deps = yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	}
	edit(deps)
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, nil, err
	}
	updated, err := module.ParsePackage(pkg.Path, buf.Bytes())
	if err != nil {
		return nil, nil, err
	}
	return updated, buf.Bytes(), nil
}
