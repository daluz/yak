// Package module finds and loads the module an "import" names: a built-in
// module of the standard library, or a file module read from a template file.
//
// A package is a directory holding a yak.pkg. A file module's path resolves
// from the root of the package the importing file is in, or from the
// directory of the importing file when it is in none, unless the package's
// yak.pkg maps the path, or a prefix of it, onto one of its dependencies.
package module

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/daluz/yak/internal/semver"
)

const (
	// Std is the first segment of every standard library module. It never
	// names a file, and a yak.pkg cannot map it.
	Std = "std"
	// PkgFile is the name of the file that makes a directory a package.
	PkgFile = "yak.pkg"
	// Ext is the extension of a template, a module that can be rendered.
	Ext = ".yak"
	// ExtLibrary is the extension of a library, a module that can only be
	// imported.
	ExtLibrary = ".yakl"
)

// Resolve returns the file that path names when it is imported by the file
// at from.
func Resolve(from string, path []string) (string, error) {
	return resolve(from, path, nil)
}

func resolve(from string, path []string, roots *vendorRoots) (string, error) {
	dir, segs := filepath.Dir(from), path
	pkg, err := FindPackage(dir)
	if err != nil {
		return "", err
	}
	if pkg != nil {
		if roots != nil {
			if err := roots.bind(pkg); err != nil {
				return "", err
			}
		}
		dir = pkg.Root()
		target, rest, err := pkg.resolve(path)
		switch {
		case err != nil:
			return "", err
		case target != "" && len(rest) == 0:
			return target, nil
		case target != "":
			dir, segs = target, rest
		}
	}
	return lookup(dir, segs, strings.Join(path, "."))
}

// ResolveFile returns the file that the quoted path names when it is
// imported by the file at from. Only a file in no package can import one,
// and the path must name a template or a library beneath from's directory.
func ResolveFile(from, path string) (string, error) {
	dir := filepath.Dir(from)
	pkg, err := FindPackage(dir)
	if err != nil {
		return "", err
	}
	if pkg != nil {
		return "", fmt.Errorf("%q is a file path, which a file inside the package %s at %s cannot import; import it by its dotted path or name it in %s",
			path, pkg.Name, pkg.Root(), PkgFile)
	}
	if !isModule(path) {
		return "", fmt.Errorf("%q names no module; a file path ends in %s or %s", path, Ext, ExtLibrary)
	}
	if !filepath.IsLocal(filepath.FromSlash(path)) {
		return "", fmt.Errorf("%q is not a path beneath %s", path, dir)
	}
	file := filepath.Join(dir, filepath.FromSlash(path))
	info, err := os.Stat(file)
	switch {
	case err != nil:
		return "", fmt.Errorf("no module %q: %s does not exist", path, file)
	case info.IsDir():
		return "", fmt.Errorf("%q is a directory; import one of the modules in it", path)
	}
	return file, nil
}

// lookup finds the module that segs names under dir: the directories of
// every segment but the last, and the template or library that the last one
// names. name is the whole path as the import wrote it.
func lookup(dir string, segs []string, name string) (string, error) {
	base := filepath.Join(append([]string{dir}, segs...)...)
	var found []string
	for _, ext := range []string{Ext, ExtLibrary} {
		if _, err := os.Stat(base + ext); err == nil {
			found = append(found, base+ext)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 2:
		return "", fmt.Errorf("%q names both %s and %s; keep only one of them", name, found[0], found[1])
	}
	if info, err := os.Stat(base); err == nil && info.IsDir() {
		return "", fmt.Errorf("%q is a directory; import one of the modules in it", name)
	}
	return "", fmt.Errorf("no module %q: neither %s nor %s exists", name, base+Ext, base+ExtLibrary)
}

// isModule reports whether path names a module's file rather than a
// directory.
func isModule(path string) bool {
	return strings.HasSuffix(path, Ext) || strings.HasSuffix(path, ExtLibrary)
}

// Package is a parsed yak.pkg.
type Package struct {
	// Path is the yak.pkg file, whose directory is the package root.
	Path    string
	Name    string
	Version string
	// Context is the package's context file as it was written, relative to
	// the package root, or empty when it has none.
	Context string
	// Outputs names the optional template that selects the package's outputs.
	Outputs string
	// Dependencies maps a dotted module path onto the location it was
	// written as.
	Dependencies map[string]string
	// Versions maps the remote dependencies onto their version specs.
	Versions map[string]string
	// vendorRoot is the package sharing its vendor directory with this
	// package, when the rendering's entry point is known.
	vendorRoot string
}

// Root is the directory of the package.
func (p *Package) Root() string { return filepath.Dir(p.Path) }

// ContextPath answers the package's context file, or the empty string when
// it has none.
func (p *Package) ContextPath() string {
	if p.Context == "" {
		return ""
	}
	return filepath.Join(p.Root(), filepath.FromSlash(p.Context))
}

// OutputsPath answers the outputs hook's path, or the empty string.
func (p *Package) OutputsPath() string {
	if p.Outputs == "" {
		return ""
	}
	return filepath.Join(p.Root(), filepath.FromSlash(p.Outputs))
}

// IsContext reports whether path names the package's context file.
func (p *Package) IsContext(path string) bool {
	return samePath(path, p.ContextPath())
}

// IsHook reports whether path names either of the package's hooks.
func (p *Package) IsHook(path string) bool {
	return p.IsContext(path) || samePath(path, p.OutputsPath())
}

func samePath(path, hook string) bool {
	if hook == "" {
		return false
	}
	want, err := filepath.Abs(hook)
	if err != nil {
		return false
	}
	got, err := filepath.Abs(path)
	return err == nil && got == want
}

// FindPackage reads the nearest yak.pkg in dir or above it, and answers nil
// when there is none.
func FindPackage(dir string) (*Package, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	for {
		if pkg, err := ReadPackage(dir); pkg != nil || err != nil {
			return pkg, err
		}
		parent := filepath.Dir(abs)
		if parent == abs {
			return nil, nil
		}
		abs, dir = parent, filepath.Join(dir, "..")
	}
}

// ReadPackage reads the yak.pkg in dir, and answers nil when there is none.
func ReadPackage(dir string) (*Package, error) {
	path := filepath.Join(dir, PkgFile)
	src, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	return ParsePackage(path, src)
}

// ParsePackage parses src as the yak.pkg at path.
func ParsePackage(path string, src []byte) (*Package, error) {
	var doc struct {
		Package struct {
			Name        string    `yaml:"name"`
			Version     string    `yaml:"version"`
			Description string    `yaml:"description"`
			Context     yaml.Node `yaml:"context"`
		} `yaml:"package"`
		Hooks struct {
			Context yaml.Node `yaml:"context"`
			Outputs yaml.Node `yaml:"outputs"`
		} `yaml:"hooks"`
		Dependencies yaml.Node `yaml:"dependencies"`
	}
	dec := yaml.NewDecoder(bytes.NewReader(src))
	dec.KnownFields(true)
	if err := dec.Decode(&doc); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if err := dec.Decode(new(yaml.Node)); err == nil {
		return nil, fmt.Errorf("%s: it holds more than one document", path)
	} else if !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if doc.Package.Name == "" {
		return nil, fmt.Errorf("%s: the package has no name; give it one as package.name", path)
	}
	if !IsName(doc.Package.Name) {
		return nil, fmt.Errorf("%s: %q cannot name a package; a package name is an identifier", path, doc.Package.Name)
	}
	key, node := "hooks.context", &doc.Hooks.Context
	if doc.Package.Context.Kind != 0 {
		if node.Kind != 0 {
			return nil, fmt.Errorf("%s: give only one of hooks.context and package.context", path)
		}
		key, node = "package.context", &doc.Package.Context
	}
	context, err := hookFile(path, key, node)
	if err != nil {
		return nil, err
	}
	outputs, err := hookFile(path, "hooks.outputs", &doc.Hooks.Outputs)
	if err != nil {
		return nil, err
	}
	pkg := &Package{Path: path, Name: doc.Package.Name, Version: doc.Package.Version, Context: context, Outputs: outputs,
		Dependencies: map[string]string{}, Versions: map[string]string{}}
	if outputs != "" && pkg.OutputsPath() == pkg.ContextPath() {
		return nil, fmt.Errorf("%s: the context and outputs hooks must name different templates", path)
	}
	deps := &doc.Dependencies
	if deps.Kind != 0 && deps.Kind != yaml.SequenceNode {
		return nil, fmt.Errorf("%s: dependencies must be a list of entries of name, source and version", path)
	}
	for i, n := range deps.Content {
		if err := dependency(pkg, fmt.Sprintf("dependencies[%d]", i), n); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	return pkg, nil
}

// dependency reads the entry of dependencies written at label into pkg.
func dependency(pkg *Package, label string, n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("%s must be a mapping of name, source and version", label)
	}
	fields := map[string]string{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i].Value, n.Content[i+1]
		if k != "name" && k != "source" && k != "version" {
			return fmt.Errorf("%s.%s is not a key of a dependency; it takes name, source and version", label, k)
		}
		if _, ok := fields[k]; ok {
			return fmt.Errorf("%s.%s is given twice", label, k)
		}
		if v.Kind != yaml.ScalarNode || v.Tag != "!!str" || v.Value == "" {
			return fmt.Errorf("%s.%s must be a string", label, k)
		}
		fields[k] = v.Value
	}
	name, source, version := fields["name"], fields["source"], fields["version"]
	switch {
	case name == "":
		return fmt.Errorf("%s has no name; give the import path it goes under", label)
	case source == "":
		return fmt.Errorf("%s has no source; name a path or a remote package", label)
	}
	if err := modulePath(name); err != nil {
		return fmt.Errorf("%s.name: %w", label, err)
	}
	if strings.Split(name, ".")[0] == Std {
		return fmt.Errorf("%s.name: %q is reserved for the standard library and cannot be mapped", label, name)
	}
	if _, ok := pkg.Dependencies[name]; ok {
		return fmt.Errorf("%s.name: %q names two dependencies", label, name)
	}
	if !IsRemote(source) {
		if version != "" {
			return fmt.Errorf("%s: the local path %s has no version; leave version out", label, source)
		}
		pkg.Dependencies[name] = source
		return nil
	}
	src, err := ParseSource(source)
	if err != nil {
		return fmt.Errorf("%s.source: %w", label, err)
	}
	if src.Ref != "" {
		return fmt.Errorf("%s.source: %s names %q; leave it out of the source and give a version", label, source, src.Ref)
	}
	if version == "" {
		return fmt.Errorf("%s has no version; give the versions of %s it accepts, such as \"^1.2.0\"", label, source)
	}
	if _, bad, ok := semver.ParseConstraint(version); !ok {
		if bad == "" {
			return fmt.Errorf("%s.version: %q has an empty range", label, version)
		}
		return fmt.Errorf("%s.version: cannot read %q in %q", label, bad, version)
	}
	pkg.Dependencies[name] = source
	pkg.Versions[name] = version
	return nil
}

func modulePath(key string) error {
	for _, s := range strings.Split(key, ".") {
		if !IsName(s) {
			return fmt.Errorf("%q is not a module path", key)
		}
	}
	return nil
}

// hookFile reads a single template path beneath the package root.
func hookFile(path, key string, n *yaml.Node) (string, error) {
	_, kind, _ := strings.Cut(key, ".")
	switch {
	case n.Kind == 0:
		return "", nil
	case n.Kind == yaml.SequenceNode:
		return "", fmt.Errorf("%s: %s names one %s template that answers the %s, not a list of %s files", path, key, Ext, kind, kind)
	case n.Kind != yaml.ScalarNode || n.Tag != "!!str":
		return "", fmt.Errorf("%s: %s must name a %s template", path, key, Ext)
	}
	c := n.Value
	if !filepath.IsLocal(filepath.FromSlash(c)) {
		return "", fmt.Errorf("%s: the %s file %q is not a path beneath the package root", path, kind, c)
	}
	if !strings.HasSuffix(c, Ext) {
		return "", fmt.Errorf("%s: the %s file %q is not a %s template", path, kind, c, Ext)
	}
	return c, nil
}

// IsName reports whether s can be written as one segment of an import path,
// which is an identifier.
func IsName(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		letter := r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
		if !letter && (i == 0 || r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// resolve applies the longest dependency whose key is a prefix of path. It
// answers the location the dependency maps to and the segments of path left
// below it, or an empty location when no dependency covers the path. A
// location that is a module has nothing left below it; one that is a package
// always does.
func (p *Package) resolve(path []string) (string, []string, error) {
	var key []string
	for k := range p.Dependencies {
		segs := strings.Split(k, ".")
		if len(segs) > len(path) || len(segs) <= len(key) {
			continue
		}
		if strings.Join(path[:len(segs)], ".") == k {
			key = segs
		}
	}
	if key == nil {
		return "", nil, nil
	}
	name := strings.Join(key, ".")
	rest := path[len(key):]
	target, err := p.Locate(name)
	if err != nil {
		return "", nil, err
	}
	if isModule(target) && len(rest) > 0 {
		return "", nil, fmt.Errorf("%s maps %q to the module %s, so %q is not inside a package",
			p.Path, name, target, strings.Join(path, "."))
	}
	if !isModule(target) && len(rest) == 0 {
		return "", nil, fmt.Errorf("%s maps %q to the package %s; import one of the modules in it",
			p.Path, name, target)
	}
	return target, rest, nil
}

// Locate answers the module's file or the package's directory that the
// dependency name of p maps to, in the vendor directory when it is remote.
func (p *Package) Locate(name string) (string, error) {
	target, ok := p.Dependencies[name]
	if !ok {
		return "", fmt.Errorf("%s has no dependency %q", p.Path, name)
	}
	if IsRemote(target) {
		src, err := ParseSource(target)
		if err != nil {
			return "", fmt.Errorf("%s maps %q to %w", p.Path, name, err)
		}
		vendor, dir, ok := p.vendored(src.Key)
		if !ok {
			return "", fmt.Errorf("%s maps %q to %s, which is not vendored; run yak sync", p.Path, name, target)
		}
		if err := checkVendored(vendor, src, p.Versions[name], target); err != nil {
			return "", fmt.Errorf("%s maps %q to %s, but %w", p.Path, name, target, err)
		}
		target = filepath.Join(dir, filepath.FromSlash(src.Dir))
	} else if !filepath.IsAbs(target) {
		target = filepath.Join(p.Root(), target)
	}
	if isModule(target) {
		if _, err := os.Stat(target); err != nil {
			return "", fmt.Errorf("%s maps %q to %s, which does not exist", p.Path, name, target)
		}
		return target, nil
	}
	if _, err := os.Stat(filepath.Join(target, PkgFile)); err != nil {
		return "", fmt.Errorf("%s maps %q to %s, which is not a package: it holds no %s",
			p.Path, name, target, PkgFile)
	}
	return target, nil
}
