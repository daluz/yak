package module

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// VendorDir is the directory beneath a package root that holds the remote
// packages it depends on, each under its Source's Key.
const VendorDir = "vendor"

// IsRemote reports whether a dependency's target names a remote package
// rather than a local path.
func IsRemote(target string) bool {
	return strings.Contains(target, "://")
}

// A rendering shares one flat vendor tree with every package beneath its
// root. A local dependency outside that tree starts one of its own.
type vendorRoots []string

func (roots *vendorRoots) bind(p *Package) error {
	dir, err := filepath.Abs(p.Root())
	if err != nil {
		return err
	}
	for _, root := range *roots {
		if rel, err := filepath.Rel(root, dir); err == nil && filepath.IsLocal(rel) {
			p.vendorRoot = root
			return nil
		}
	}
	*roots = append(*roots, dir)
	p.vendorRoot = dir
	return nil
}

// vendored looks up key in the rendering's vendor tree. Only a standalone
// lookup, without an entry point, searches the enclosing directories.
func (p *Package) vendored(key string) (string, string, bool) {
	dir := p.vendorRoot
	if dir == "" {
		var err error
		dir, err = filepath.Abs(p.Root())
		if err != nil {
			return "", "", false
		}
	}
	for {
		vendor := filepath.Join(dir, VendorDir)
		v := filepath.Join(vendor, filepath.FromSlash(key))
		if info, err := os.Stat(v); err == nil && info.IsDir() {
			return vendor, v, true
		}
		parent := filepath.Dir(dir)
		if p.vendorRoot != "" || parent == dir {
			return "", "", false
		}
		dir = parent
	}
}

// A Source is a remote package, written as
// git+SCHEME://HOST/REPOSITORY[//DIR][@REF] or
// oci://REGISTRY/REPOSITORY[:TAG|@DIGEST]. A dependency names no ref; its
// version picks one.
type Source struct {
	// OCI marks a package in an OCI registry rather than a git repository.
	OCI bool
	// Repo is the URL that git clones, or the registry and repository of an
	// OCI package.
	Repo string
	// Dir is the directory of the repository holding the package, or "" for
	// its root.
	Dir string
	// Ref is the branch, tag or commit to check out, or "" for the
	// repository's default branch; for an OCI package, the tag or the
	// digest, or "" for none.
	Ref string
	// Key names the repository beneath VendorDir: its host and path.
	Key string
}

// gitSchemes are the schemes a git source can be fetched over.
var gitSchemes = []string{"https", "ssh", "file"}

// ParseSource parses the target of a remote dependency.
func ParseSource(target string) (Source, error) {
	var src Source
	var err error
	if rest, ok := strings.CutPrefix(target, "oci://"); ok {
		src, err = parseOCI(target, rest)
	} else {
		src, err = parseGit(target)
	}
	if err == nil && (src.Key == "." || !filepath.IsLocal(filepath.FromSlash(src.Key))) {
		return Source{}, fmt.Errorf("%s: names no repository", target)
	}
	return src, err
}

// parseGit parses a target written as git+SCHEME://.
func parseGit(target string) (Source, error) {
	rest, ok := strings.CutPrefix(target, "git+")
	if !ok {
		return Source{}, fmt.Errorf("%s: a remote package is written as git+https://, git+ssh://, git+file:// or oci://", target)
	}
	scheme, rest, _ := strings.Cut(rest, "://")
	known := false
	for _, s := range gitSchemes {
		known = known || s == scheme
	}
	if !known {
		return Source{}, fmt.Errorf("%s: git cannot fetch over %q; use one of %s", target, scheme, strings.Join(gitSchemes, ", "))
	}
	authority, repo, _ := strings.Cut(rest, "/")
	src := Source{}
	repo, src.Ref, ok = strings.Cut(repo, "@")
	if ok && src.Ref == "" {
		return Source{}, fmt.Errorf("%s: nothing follows %q; name a branch, tag or commit, or leave the %q out", target, "@", "@")
	}
	repo, src.Dir, ok = strings.Cut(repo, "//")
	if ok && (src.Dir == "" || path.Clean(src.Dir) != src.Dir || strings.HasPrefix(src.Dir, "..") || path.IsAbs(src.Dir)) {
		return Source{}, fmt.Errorf("%s: %q is not a directory inside the repository", target, src.Dir)
	}
	host := authority
	if _, after, ok := strings.Cut(host, "@"); ok {
		host = after
	}
	host, _, _ = strings.Cut(host, ":")
	key := path.Clean(path.Join(host, strings.TrimSuffix(repo, ".git")))
	if repo == "" {
		return Source{}, fmt.Errorf("%s: names no repository", target)
	}
	src.Repo = scheme + "://" + authority + "/" + repo
	src.Key = key
	return src, nil
}

// parseOCI parses rest, which target writes after "oci://".
func parseOCI(target, rest string) (Source, error) {
	registry, repo, _ := strings.Cut(rest, "/")
	var ref string
	if r, digest, ok := strings.Cut(repo, "@"); ok {
		repo, ref = r, digest
	} else if i := strings.LastIndex(repo, ":"); i >= 0 {
		repo, ref = repo[:i], repo[i+1:]
	}
	if registry == "" || repo == "" || path.Clean(repo) != repo || strings.HasPrefix(repo, "..") {
		return Source{}, fmt.Errorf("%s: names no repository; write oci://REGISTRY/REPOSITORY", target)
	}
	host, _, _ := strings.Cut(registry, ":")
	return Source{OCI: true, Repo: registry + "/" + repo, Ref: ref, Key: host + "/" + repo}, nil
}
