package cli

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/daluz/yak/internal/ctxfile"
	"github.com/daluz/yak/internal/engine"
	"github.com/daluz/yak/internal/eval"
	"github.com/daluz/yak/internal/module"
	"github.com/daluz/yak/internal/render"
)

func (b *renderBatch) tree(r renderRequest, dir, base string) error {
	found, err := b.discover(r, filepath.Clean(dir), base)
	if err == nil && !found {
		return fmt.Errorf("no %s templates beneath %s", module.Ext, dir)
	}
	return err
}

// discover stops at each package boundary. Even an empty plan counts as
// a selection; a nested package holding only libraries does not.
func (b *renderBatch) discover(r renderRequest, dir, base string) (bool, error) {
	pkg, err := module.FindPackage(dir)
	if err != nil {
		return false, err
	}
	if pkg != nil {
		b.sources = append(b.sources, pkg.ContextPath(), pkg.OutputsPath())
	}
	atRoot := pkg != nil && pkg.Root() == dir
	if atRoot {
		parent := r.entered
		if r.skipCtx {
			r.entered = module.NewContexts(nil)
		} else {
			r.entered = engine.NewContexts(r.nonStrict, r.skipChecks)
		}
		if err := r.entered.BindPackage(parent, pkg); err != nil {
			return false, err
		}
	}
	planned := atRoot && pkg.Outputs != ""
	if planned {
		key, err := filepath.Abs(dir)
		if err != nil {
			return false, err
		}
		key, err = filepath.EvalSymlinks(key)
		if err != nil {
			return false, err
		}
		if b.active[key] {
			return false, fmt.Errorf("package rendering cycle at %s", pkg.Path)
		}
		b.active[key] = true
		defer delete(b.active, key)
	}

	var templates []string
	found := false
	err = walkSources(dir, func(file string, d fs.DirEntry) error {
		if file == dir {
			return nil
		}
		rel, err := filepath.Rel(dir, file)
		if err != nil {
			return err
		}
		if d.IsDir() {
			if _, err := os.Stat(filepath.Join(file, module.PkgFile)); err == nil {
				if !planned {
					selected, err := b.discover(r, file, filepath.Join(base, rel))
					if err != nil {
						return err
					}
					found = found || selected
				}
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(file, module.Ext) {
			return nil
		}
		if pkg != nil && pkg.IsHook(file) {
			return nil
		}
		b.sources = append(b.sources, file)
		templates = append(templates, rel)
		return nil
	})
	if err != nil || (!planned && len(templates) == 0) {
		return found, err
	}
	if atRoot {
		if err := r.enter(pkg); err != nil {
			return false, err
		}
	}
	if planned {
		return true, b.outputs(r, pkg, base, templates)
	}
	for _, rel := range templates {
		if err := b.add(r, dir, base, rel, ""); err != nil {
			return false, err
		}
	}
	return true, nil
}

func (r *renderRequest) enter(pkg *module.Package) error {
	var err error
	if r.context == nil {
		r.context, err = ctxfile.Load(r.contexts)
		if err != nil {
			return err
		}
	}
	r.context, err = r.entered.Enter(pkg, r.context)
	return err
}

func (b *renderBatch) outputs(r renderRequest, pkg *module.Package, base string, templates []string) error {
	file := pkg.OutputsPath()
	opts := render.DefaultOptions()
	opts.KeepNullDocuments = true
	data, err := r.render(file, opts)
	if err != nil {
		return err
	}
	v, err := ctxfile.ValueYAML(file, data)
	if err != nil {
		return err
	}
	plan, ok := v.(*eval.Array)
	if !ok {
		return fmt.Errorf("%s: the outputs hook must return a sequence, found %s", file, v.TypeName())
	}
	for i, item := range plan.Items() {
		v, err := item.Value.Value()
		if err != nil {
			return err
		}
		if _, null := v.(eval.Null); null {
			continue
		}
		entry, err := decodeOutput(v)
		if err == nil {
			err = b.selectOutput(r, pkg, base, templates, entry)
		}
		if err != nil {
			return fmt.Errorf("%s: outputs[%d]: %w", file, i, err)
		}
	}
	return nil
}

type outputEntry struct {
	selector string
	source   string
	output   string
	context  *eval.Object
}

func decodeOutput(v eval.Value) (outputEntry, error) {
	var e outputEntry
	obj, ok := v.(*eval.Object)
	if !ok {
		return e, fmt.Errorf("expected a mapping or null, found %s", v.TypeName())
	}
	for _, f := range obj.Fields() {
		value, err := f.Value.Value()
		if err != nil {
			return e, err
		}
		switch f.Name {
		case "context":
			e.context, ok = value.(*eval.Object)
			if !ok {
				return e, fmt.Errorf("context must be a mapping, found %s", value.TypeName())
			}
		case "template", "glob", "dependency", "output":
			s, ok := value.(eval.String)
			if !ok || s == "" {
				return e, fmt.Errorf("%s must be a nonempty string", f.Name)
			}
			name := string(s)
			if f.Name != "dependency" {
				name = filepath.FromSlash(name)
				if !filepath.IsLocal(name) {
					return e, fmt.Errorf("%s must be a relative path beneath its root, found %q", f.Name, s)
				}
				name = filepath.Clean(name)
			}
			if f.Name == "output" {
				e.output = name
				continue
			}
			if e.selector != "" {
				return e, fmt.Errorf("give only one of template, glob and dependency")
			}
			e.selector, e.source = f.Name, name
		default:
			return e, fmt.Errorf("unknown output key %q", f.Name)
		}
	}
	if e.selector == "" {
		return e, fmt.Errorf("give one of template, glob and dependency")
	}
	if e.selector == "template" && e.output == "." {
		return e, fmt.Errorf("output must name a file")
	}
	return e, nil
}

func (b *renderBatch) selectOutput(r renderRequest, pkg *module.Package, base string, templates []string, e outputEntry) error {
	if e.context != nil {
		r.context = e.context
	}
	switch e.selector {
	case "dependency":
		dir, err := pkg.Locate(e.source)
		if err != nil {
			return err
		}
		if strings.HasSuffix(dir, module.Ext) || strings.HasSuffix(dir, module.ExtLibrary) {
			return fmt.Errorf("dependency %q is a module, not a package", e.source)
		}
		if e.output == "" {
			e.output = e.source
		}
		return b.tree(r, dir, filepath.Join(base, e.output))
	case "template":
		if !slices.Contains(templates, e.source) {
			return fmt.Errorf("%q is not a renderable template of %s", e.source, pkg.Name)
		}
		return b.add(r, pkg.Root(), base, e.source, e.output)
	}
	pattern := strings.Split(filepath.ToSlash(e.source), "/")
	for _, segment := range pattern {
		if _, err := path.Match(segment, ""); err != nil {
			return fmt.Errorf("malformed glob %q", e.source)
		}
	}
	matched := false
	for _, rel := range templates {
		if matchTemplate(pattern, strings.Split(filepath.ToSlash(rel), "/")) {
			matched = true
			if err := b.add(r, pkg.Root(), filepath.Join(base, e.output), rel, ""); err != nil {
				return err
			}
		}
	}
	if !matched {
		return fmt.Errorf("glob %q matches no renderable templates", e.source)
	}
	return nil
}

// Match the same segments as files.glob, but only against discovered
// templates. On a mismatch let the last ** consume one more segment.
func matchTemplate(pattern, name []string) bool {
	i, j, star, retry := 0, 0, -1, 0
	for j < len(name) {
		if i < len(pattern) {
			if pattern[i] == "**" {
				star, retry = i, j
				i++
				continue
			}
			if ok, _ := path.Match(pattern[i], name[j]); ok {
				i++
				j++
				continue
			}
		}
		if star < 0 {
			return false
		}
		retry++
		i, j = star+1, retry
	}
	return i == len(pattern)
}
