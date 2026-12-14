package module

import (
	"fmt"
	"path/filepath"

	"github.com/daluz/yak/internal/eval"
)

// Contexts decides the context each file module is evaluated against. One
// is shared by every document of a rendering, the package context files it
// evaluates included.
//
// A module is evaluated against its importer's context, unless the import
// enters a package that names a context file: the module then reads what
// that file renders against the importer's context. Entering a package back
// through a cycle of imports reads the context the package had when the
// cycle first entered it.
type Contexts struct {
	roots vendorRoots
	eval  func(path string, context eval.Value, c *Contexts) (eval.Value, error)
	// owners records, for each context handed to a module, the package it
	// is the context of and the context it was rendered from.
	owners map[eval.Value]owner
	// derived holds the context each package hands its modules, keyed by
	// the package and the context it was entered with.
	derived map[derivation]eval.Value
	// active holds the packages whose context file is being evaluated.
	active map[string]bool
}

type owner struct {
	pkg    string
	parent eval.Value
}

type derivation struct {
	pkg     string
	context eval.Value
}

// NewContexts answers the contexts of a rendering that evaluates the
// context file at path against context with render, which loads the
// context file's modules with c. A nil render skips context hooks.
func NewContexts(render func(path string, context eval.Value, c *Contexts) (eval.Value, error)) *Contexts {
	return &Contexts{eval: render, owners: map[eval.Value]owner{}, derived: map[derivation]eval.Value{}, active: map[string]bool{}}
}

// BindPackage shares the parent's vendor tree during discovery, before
// any context hook runs. Import ancestry stays local to the rendering.
func (c *Contexts) BindPackage(parent *Contexts, pkg *Package) error {
	if parent != nil {
		c.roots = append(c.roots, parent.roots...)
	}
	return c.roots.bind(pkg)
}

// Enter answers the context the templates of pkg read when they are reached
// with context.
func (c *Contexts) Enter(pkg *Package, context eval.Value) (eval.Value, error) {
	if err := c.roots.bind(pkg); err != nil {
		return nil, err
	}
	if c.eval == nil {
		return context, nil
	}
	key, err := pkgKey(pkg)
	if err != nil {
		return nil, err
	}
	if c.active[key] {
		return nil, fmt.Errorf("the package %s at %s is imported while its own context file is being evaluated", pkg.Name, pkg.Root())
	}
	for v := context; v != nil; v = c.owners[v].parent {
		if c.owners[v].pkg == key {
			return v, nil
		}
	}
	d := derivation{key, context}
	if v, ok := c.derived[d]; ok {
		return v, nil
	}
	var v eval.Value
	if pkg.Context == "" {
		// Share the mapping's fields, but give this step on the import
		// path its own identity so sibling imports don't share ancestors.
		obj, ok := context.(*eval.Object)
		if !ok {
			return context, nil
		}
		view := *obj
		v = &view
	} else {
		c.active[key] = true
		v, err = c.eval(pkg.ContextPath(), context, c)
		delete(c.active, key)
		if err != nil {
			return nil, err
		}
	}
	c.owners[v] = owner{pkg: key, parent: context}
	c.derived[d] = v
	return v, nil
}

// forImport answers the context of the module at file when the file at from
// imports it with context.
func (c *Contexts) forImport(from, file string, context eval.Value) (eval.Value, error) {
	importer, err := FindPackage(filepath.Dir(from))
	if err != nil {
		return nil, err
	}
	pkg, err := FindPackage(filepath.Dir(file))
	if err != nil || pkg == nil {
		return context, err
	}
	key, err := pkgKey(pkg)
	if err != nil {
		return nil, err
	}
	if importer != nil {
		from, err := pkgKey(importer)
		if err != nil {
			return nil, err
		}
		if _, ok := c.owners[context]; !ok {
			c.owners[context] = owner{pkg: from}
		}
		if from == key {
			return context, nil
		}
	}
	return c.Enter(pkg, context)
}

func pkgKey(pkg *Package) (string, error) {
	return filepath.Abs(pkg.Path)
}
