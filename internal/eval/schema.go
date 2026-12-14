package eval

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/daluz/yak/internal/ast"
	"github.com/daluz/yak/internal/token"
)

// schema is a type a "schema" statement declares, closed over the block it
// was declared in: the names its types, defaults and checks read are the
// ones in scope there.
type schema struct {
	// name is the schema's name, or ast.SchemaRoot or ast.SchemaContext.
	name string
	decl *ast.Schema
	env  *Env
}

// label names the schema in a diagnostic.
func (s *schema) label() string {
	switch s.name {
	case ast.SchemaRoot:
		return "the document"
	case ast.SchemaContext:
		return "the context"
	}
	return fmt.Sprintf("schema %q", s.name)
}

// declare records the schemas a document declares at its top, and checks
// the context against the one it declares for it. The context is plain data,
// so it is checked in full before anything reads it, and every reader sees
// it with its defaults filled in.
func (d *docState) declare(schemas map[string]*schema) error {
	d.schemas = schemas
	s := schemas[ast.SchemaContext]
	if s == nil {
		return nil
	}
	if d.module {
		return errorf(s.decl.Pos(), "a module cannot declare a schema for the context; only the template being rendered can")
	}
	v, err := s.apply(d.context, s.decl.Pos(), false)
	if err != nil {
		return err
	}
	if err := Force(v); err != nil {
		return annotate(err, s.decl.Pos())
	}
	d.context = v
	return nil
}

// evalTag checks the value a tag is written on against the schema it names.
// A mapping written right after the tag is the value checked, so its own
// entries read the defaults it is given; any other mapping is copied first,
// leaving the one it was read from as it was.
func evalTag(node *ast.Tag, env *Env) (Value, error) {
	s, err := env.findSchema(node.Module, node.Name, node.Pos(), true)
	if err != nil {
		return nil, err
	}
	v, err := evalNode(node.X, env)
	if err != nil {
		return nil, err
	}
	_, fresh := node.X.(*ast.Mapping)
	return s.apply(v, node.X.Pos(), fresh)
}

// apply checks v, written at pos, against the schema. fresh says that v is a
// mapping nothing else holds yet, which then takes the defaults itself.
func (s *schema) apply(v Value, pos token.Pos, fresh bool) (Value, error) {
	return s.check(v, s.decl.Type, site{of: s.label(), pos: pos}, fresh)
}

// findSchema answers the schema a tag or a type names. A module's schemas
// are the ones declared at the top of its document. tag says that a tag
// names it, where a "!" may have been meant as a negation.
func (e *Env) findSchema(module, name string, pos token.Pos, tag bool) (*schema, error) {
	if module != "" {
		return e.moduleSchema(module, name, pos)
	}
	for sc := e.scope; sc != nil; sc = sc.outer {
		if s, ok := sc.schemas[name]; ok {
			return s, nil
		}
	}
	if t, ok := e.lookup(name); ok {
		if _, fn := t.node.(*ast.Function); fn {
			return nil, errorf(pos, "%q is a function, not a schema; call it as %s(...)", name, name)
		}
		return nil, errorf(pos, "%q is a binding, not a schema", name)
	}
	if _, ok := e.doc.session.builtins[name]; ok {
		return nil, errorf(pos, "%q is a function, not a schema; call it as %s(...)", name, name)
	}
	if tag {
		return nil, errorf(pos, "no schema %q is in scope; to negate a value, %q is written %q", name, "!", token.KeywordNot)
	}
	return nil, errorf(pos, "no schema or type %q is in scope", name)
}

// moduleSchema answers the schema name that the module imported as module
// declares. Reading it loads the module.
func (e *Env) moduleSchema(module, name string, pos token.Pos) (*schema, error) {
	t, ok := e.lookup(module)
	var imp *ast.Import
	if ok {
		imp, ok = t.node.(*ast.Import)
	}
	if !ok {
		return nil, errorf(pos, "%q is not an imported module, so %q names no schema", module, module+"."+name)
	}
	s := e.doc.session
	root, err := s.mods.Import(s, imp, e.doc.context)
	if err != nil {
		return nil, err
	}
	if _, err := root.Value(); err != nil {
		return nil, err
	}
	var schemas map[string]*schema
	if root.env != nil {
		schemas = root.env.doc.schemas
	}
	if sc, ok := schemas[name]; ok && sc.name != ast.SchemaRoot && sc.name != ast.SchemaContext {
		return sc, nil
	}
	return nil, errorf(pos, "module %q declares no schema %q", imp.Name(), name)
}

// site says which value a check is about: the schema or the document it
// belongs to, the path to it from there, and where it was written.
type site struct {
	of, path string
	pos      token.Pos
	// pending collects the checks left for when a value is read, for a
	// case to run them all before it decides that it matches. It is nil
	// everywhere else.
	pending *[]*Thunk
	// choosing is true only while a union is picking an alternative.
	// Its lazy fields share the flag, but a tag they read does not.
	choosing *bool
}

func (s *schema) skipping(at site) bool {
	return s.env.doc.run.SkipChecks && at.pending == nil && (at.choosing == nil || !*at.choosing)
}

func (w site) String() string {
	switch {
	case w.path == "":
		return w.of
	case strings.HasPrefix(w.path, "["):
		return fmt.Sprintf("item %s of %s", w.path, w.of)
	}
	return fmt.Sprintf("field %q of %s", w.path, w.of)
}

// field is the site of the field name, written at pos when that is known.
func (w site) field(name string, pos token.Pos) site {
	path := name
	if w.path != "" {
		path = w.path + "." + name
	}
	w.path, w.pos = path, w.at(pos)
	return w
}

// item is the site of the item at index i.
func (w site) item(i int, pos token.Pos) site {
	w.path, w.pos = fmt.Sprintf("%s[%d]", w.path, i), w.at(pos)
	return w
}

// at answers pos, or where the enclosing value was written when pos is not
// known, as it is not for what a context file holds.
func (w site) at(pos token.Pos) token.Pos {
	if pos.IsValid() {
		return pos
	}
	return w.pos
}

// How a value failed a check, which is what a union decides by: a value of
// the wrong kind fails outright, while a mapping that is missing a field was
// at least meant for the alternative that says so.
const (
	kindMisfit = 1
	deepMisfit = 2
)

func misfit(level int, pos token.Pos, format string, args ...any) *Error {
	e := errorf(pos, format, args...)
	e.misfit = level
	return e
}

func mismatch(at site, want string, v Value) *Error {
	return misfit(kindMisfit, at.pos, "%s expects %s, found %s", at, want, found(v))
}

// check checks v against the type t, which s declares, and answers v with
// the defaults its mappings declare filled in. The items of a sequence and
// the fields of a mapping are each checked when they are first read. A run
// that skips checks lets any value through, and only fills in defaults.
func (s *schema) check(v Value, t ast.Node, at site, fresh bool) (Value, error) {
	session := s.env.doc.session
	skip := s.skipping(at)
	switch t := t.(type) {
	case *ast.TypeRef:
		if t.Builtin() {
			if skip || t.Name == "any" || v.TypeName() == t.Name {
				return v, nil
			}
			return nil, mismatch(at, t.Name, v)
		}
		target, err := s.env.findSchema(t.Module, t.Name, t.Pos(), false)
		if err != nil {
			return nil, err
		}
		if session.depth >= maxCallDepth {
			return nil, errorf(t.Pos(), "%s refers to itself without ever reaching a type", target.label())
		}
		session.depth++
		defer func() { session.depth-- }()
		return target.check(v, target.decl.Type, at, fresh)
	case *ast.TypeLiteral:
		if skip {
			return v, nil
		}
		want, err := evalNode(t.Value, s.env)
		if err != nil {
			return nil, err
		}
		if eq, _ := Equal(v, want); eq {
			return v, nil
		}
		return nil, mismatch(at, describe(t), v)
	case *ast.TypeSequence:
		arr, ok := v.(*Array)
		if !ok {
			if skip {
				return v, nil
			}
			return nil, mismatch(at, "sequence", v)
		}
		items := make([]*Elem, arr.Len())
		for i, e := range arr.Items() {
			items[i] = &Elem{Comments: e.Comments, Value: s.lazy(e.Value, t.Item, at.item(i, e.Value.pos), false)}
		}
		return NewArray(items), nil
	case *ast.TypeTuple:
		arr, ok := v.(*Array)
		if !ok || arr.Len() != len(t.Items) {
			switch {
			case skip:
				return v, nil
			case !ok:
				return nil, mismatch(at, "sequence", v)
			}
			return nil, misfit(deepMisfit, at.pos, "%s expects %s, found %d", at, plural(len(t.Items), "item"), arr.Len())
		}
		items := make([]*Elem, arr.Len())
		for i, e := range arr.Items() {
			items[i] = &Elem{Comments: e.Comments, Value: s.lazy(e.Value, t.Items[i], at.item(i, e.Value.pos), false)}
		}
		return NewArray(items), nil
	case *ast.TypeMapping:
		return s.checkMapping(v, t, at, fresh)
	case *ast.TypeBind:
		return s.check(v, t.Type, at, fresh)
	case *ast.TypeUnion:
		if skip {
			// The alternative still decides which defaults are filled in,
			// so it is picked as it would be, and only a value that fits
			// none goes through as it is.
			choosing := true
			at.choosing = &choosing
			defer func() { choosing = false }()
		}
		var deep error
		for _, alt := range t.Alts {
			r, err := s.settle(v, alt, at, fresh)
			if err == nil {
				return r, nil
			}
			if skip {
				continue
			}
			if e, ok := err.(*Error); !ok || e.misfit == 0 {
				return nil, err
			} else if e.misfit == deepMisfit && deep == nil {
				deep = err
			}
		}
		if skip {
			return v, nil
		}
		if deep != nil {
			return nil, deep
		}
		return nil, mismatch(at, describe(t), v)
	case *ast.TypeCheck:
		r, err := s.check(v, t.Type, at, fresh)
		if err != nil || skip {
			return r, err
		}
		pred, err := evalNode(t.Pred, s.env)
		if err != nil {
			return nil, err
		}
		answer, err := Call(pred, t.Pred.Pos(), r)
		if err != nil {
			return nil, err
		}
		ok, isBool := answer.(Bool)
		if !isBool {
			return nil, errorf(t.Pred.Pos(), "the check of %s must answer a boolean, found %s", at, answer.TypeName())
		}
		if !ok {
			return nil, misfit(deepMisfit, at.pos, "%s is rejected by the check at %d:%d",
				at, t.Pred.Pos().Line, t.Pred.Pos().Col)
		}
		return r, nil
	}
	return nil, errorf(t.Pos(), "internal error: cannot check against %T", t)
}

// lazy answers a thunk that checks the value of t against typ when it is
// first read. An optional field may be null whatever its type.
func (s *schema) lazy(t *Thunk, typ ast.Node, at site, optional bool) *Thunk {
	checked := &Thunk{env: s.env, pos: at.pos, fn: func() (Value, error) {
		v, err := t.Value()
		if err != nil {
			return nil, err
		}
		if _, null := v.(Null); null && optional {
			return v, nil
		}
		return s.check(v, typ, at, false)
	}}
	if at.pending != nil {
		*at.pending = append(*at.pending, checked)
	}
	return checked
}

type unionTrial struct {
	outer *unionTrial
	obj   *Object
	reads []*Thunk
}

// tryFresh keeps the object that "." names, undoing both its fields and
// any reads of its defaults through local bindings on rejection.
func (s *schema) tryFresh(obj *Object, t ast.Node, at site) (Value, error) {
	original := *obj
	*obj = *copyMapping(obj)
	session := s.env.doc.session
	trial := &unionTrial{outer: session.trial, obj: obj}
	session.trial = trial
	r, err := s.check(obj, t, at, true)
	session.trial = trial.outer
	if err != nil {
		*obj = original
		for _, t := range trial.reads {
			t.state, t.val, t.err = pending, nil, nil
		}
	}
	return r, err
}

// settle checks v against t as check does. When at collects pending checks,
// it runs every one the check leaves before answering, so that a misfit
// anywhere in v is reported now.
func (s *schema) settle(v Value, t ast.Node, at site, fresh bool) (Value, error) {
	if fresh {
		return s.tryFresh(v.(*Object), t, at)
	}
	if at.pending == nil {
		return s.check(v, t, at, false)
	}
	var pending []*Thunk
	at.pending = &pending
	r, err := s.check(v, t, at, false)
	for err == nil && len(pending) > 0 {
		next := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		_, err = next.Value()
	}
	return r, err
}

// typeField is one field of a mapping type, along with the schema that wrote
// it, whose scope its type and default are read in.
type typeField struct {
	owner *schema
	decl  *ast.TypeMember
}

func copyMapping(obj *Object) *Object {
	target := NewObject()
	for _, f := range obj.Fields() {
		target.Add(f)
	}
	return target
}

// checkMapping checks the shape of a mapping: every field it needs is there,
// and every key it holds is one the type declares, unless the schema is
// open. A field written with ":?" whose value is null counts as left out,
// and a hidden one is not checked at all. The values are checked when they
// are read, and a default is evaluated with "." naming the checked mapping.
func (s *schema) checkMapping(v Value, t *ast.TypeMapping, at site, fresh bool) (Value, error) {
	skip := s.skipping(at)
	obj, ok := v.(*Object)
	if !ok {
		if skip {
			return v, nil
		}
		return nil, mismatch(at, "mapping", v)
	}
	fields, keys, err := s.members(t, map[*ast.TypeMapping]bool{})
	if err != nil {
		return nil, err
	}
	declared := make(map[string]typeField, len(fields))
	names := make([]string, len(fields))
	for i, m := range fields {
		declared[m.decl.Name] = m
		names[i] = m.decl.Name
	}

	// Keep the checks in the input's field order, including defaults
	// that replace a null ":?" entry.
	check := make([]struct {
		field      typeField
		useDefault bool
	}, obj.Len())
	present := map[string]bool{}
	for i, f := range obj.Fields() {
		if f.Hidden {
			continue
		}
		m, isDeclared := declared[f.Name]
		if f.HideNull {
			fv, err := f.Value.Value()
			if err != nil {
				return nil, err
			}
			if _, null := fv.(Null); null {
				if isDeclared && m.decl.Default != nil {
					present[f.Name] = true
					check[i].field, check[i].useDefault = m, true
				}
				continue
			}
		}
		fieldAt := at.field(f.Name, f.Value.pos)
		switch {
		case isDeclared:
			present[f.Name] = true
			check[i].field = m
		case keys != nil:
			if _, err := keys.owner.check(String(f.Name), keys.decl.Key, fieldAt, false); err != nil && !skip {
				if e, ok := err.(*Error); !ok || e.misfit == 0 {
					return nil, err
				}
				return nil, misfit(deepMisfit, fieldAt.pos, "%s has a key %q, which is not %s",
					at, f.Name, describe(keys.decl.Key))
			}
			check[i].field = *keys
		case !s.decl.Open && !skip:
			return nil, misfit(deepMisfit, fieldAt.pos, "%s has no field %q%s", at, f.Name, declaredFields(names))
		}
	}
	for _, m := range fields {
		if !skip && !present[m.decl.Name] && m.decl.Default == nil && !m.decl.Optional {
			return nil, misfit(deepMisfit, at.pos, "%s needs a field %q", at, m.decl.Name)
		}
	}

	target := obj
	if !fresh {
		target = copyMapping(obj)
	}
	// settle pops a stack. Reverse only this mapping's pending checks.
	start := 0
	if at.pending != nil {
		start = len(*at.pending)
	}
	for i, c := range check {
		m := c.field
		if m.decl == nil {
			continue
		}
		f := target.fields[i]
		fieldAt := at.field(f.Name, f.Value.pos)
		if c.useDefault {
			f.Value = m.owner.defaulted(target, m, fieldAt)
		} else {
			f.Value = m.owner.lazy(f.Value, m.decl.Type, fieldAt, m.decl.Optional)
		}
	}
	for _, m := range fields {
		if _, written := obj.Lookup(m.decl.Name); !written && m.decl.Default != nil {
			target.Set(m.decl.Name, false, m.owner.defaulted(target, m, at.field(m.decl.Name, m.decl.Default.Pos())))
		}
	}
	if at.pending != nil {
		slices.Reverse((*at.pending)[start:])
	}
	return target, nil
}

// defaulted answers the default of the field m declares, checked against
// its type like a value that was written.
func (s *schema) defaulted(target *Object, m typeField, at site) *Thunk {
	def := &Thunk{node: m.decl.Default, env: s.env.pushSelf(target), pos: m.decl.Default.Pos()}
	return s.lazy(def, m.decl.Type, at, m.decl.Optional)
}

// declaredFields lists the fields a mapping type declares, for a diagnostic
// about one it does not.
func declaredFields(names []string) string {
	if len(names) == 0 {
		return " (it declares none)"
	}
	return "; it declares " + quoteNames(names)
}

// members answers the fields of t in order, with the ones a "<<" merges in
// taking the place of the merge, and a field written below overriding one
// of the same name above it, as in a mapping. It answers the "(K): V" member
// that types the other keys too, or nil.
func (s *schema) members(t *ast.TypeMapping, seen map[*ast.TypeMapping]bool) ([]typeField, *typeField, error) {
	if seen[t] {
		return nil, nil, errorf(t.Pos(), "this mapping type merges itself")
	}
	seen[t] = true
	defer delete(seen, t)
	var out []typeField
	var keys *typeField
	index := map[string]int{}
	add := func(m typeField) {
		if i, ok := index[m.decl.Name]; ok {
			out[i] = m
			return
		}
		index[m.decl.Name] = len(out)
		out = append(out, m)
	}
	for _, decl := range t.Members {
		switch {
		case decl.Merge:
			owner, mt, err := s.mappingType(decl.Type)
			if err != nil {
				return nil, nil, err
			}
			merged, mergedKeys, err := owner.members(mt, seen)
			if err != nil {
				return nil, nil, err
			}
			for _, m := range merged {
				add(m)
			}
			if mergedKeys != nil {
				keys = mergedKeys
			}
		case decl.Key != nil:
			keys = &typeField{owner: s, decl: decl}
		default:
			add(typeField{owner: s, decl: decl})
		}
	}
	return out, keys, nil
}

// mappingType answers the mapping type that t is or names, and the schema
// whose scope it is read in, for a "<<" to merge.
func (s *schema) mappingType(t ast.Node) (*schema, *ast.TypeMapping, error) {
	for range maxCallDepth {
		switch tt := t.(type) {
		case *ast.TypeMapping:
			return s, tt, nil
		case *ast.TypeRef:
			if !tt.Builtin() {
				target, err := s.env.findSchema(tt.Module, tt.Name, tt.Pos(), false)
				if err != nil {
					return nil, nil, err
				}
				s, t = target, target.decl.Type
				continue
			}
		}
		return nil, nil, errorf(t.Pos(), "%q merges the fields of a mapping type, found %s", "<<", describe(t))
	}
	return nil, nil, errorf(t.Pos(), "%s refers to itself without ever reaching a type", s.label())
}

// describe writes a type the way a diagnostic names it.
func describe(t ast.Node) string {
	switch t := t.(type) {
	case *ast.TypeRef:
		if t.Builtin() {
			return t.Name
		}
		if t.Module != "" {
			return fmt.Sprintf("schema %q", t.Module+"."+t.Name)
		}
		return fmt.Sprintf("schema %q", t.Name)
	case *ast.TypeLiteral:
		switch v := t.Value.(type) {
		case *ast.String:
			return strconv.Quote(v.Literal())
		case *ast.Int:
			return strconv.FormatInt(v.Value, 10)
		case *ast.Float:
			return strconv.FormatFloat(v.Value, 'g', -1, 64)
		case *ast.Bool:
			return strconv.FormatBool(v.Value)
		}
		return "null"
	case *ast.TypeSequence:
		return "sequence"
	case *ast.TypeTuple:
		items := make([]string, len(t.Items))
		for i, item := range t.Items {
			items[i] = describe(item)
		}
		return "[" + strings.Join(items, ", ") + "]"
	case *ast.TypeMapping:
		return "mapping"
	case *ast.TypeUnion:
		alts := make([]string, len(t.Alts))
		for i, alt := range t.Alts {
			alts[i] = describe(alt)
		}
		return strings.Join(alts, " or ")
	case *ast.TypeCheck:
		return describe(t.Type)
	case *ast.TypeBind:
		return describe(t.Type)
	}
	return "a type"
}

// found writes a value for a diagnostic about it: a scalar as itself, and
// anything else by its type.
func found(v Value) string {
	if s, ok := v.(String); ok {
		return strconv.Quote(string(s))
	}
	if requireScalar(v) == nil {
		text, _ := stringify(v)
		if _, ok := v.(Float); ok && !strings.ContainsAny(text, ".e") {
			text += ".0"
		}
		return text
	}
	return v.TypeName()
}

// CheckSchemas checks the schemas doc declares, wherever it declares them,
// and the tags it writes, without evaluating doc: every schema a type or a
// tag names is in scope, and every "<<" in a mapping type merges a mapping
// type without coming back to itself. Naming a module's schema loads the
// module, as it does when rendering.
func CheckSchemas(doc *ast.Document, run Run, mods Modules) error {
	s := newSession(run, mods)
	return checkNames(doc.Body, &Env{doc: &docState{yak: yakMapping(run), run: run, session: s, context: NewObject()}})
}

// checkNames checks the schemas and tags beneath n, which is read in env.
func checkNames(n ast.Node, env *Env) error {
	switch n := n.(type) {
	case *ast.Mapping:
		r := env.pushBindings(n.Binds)
		if err := checkBindings(n.Binds, r); err != nil {
			return err
		}
		for _, e := range n.Entries {
			if err := checkAll(r.at(e.KeyPos), e.Key, e.Value); err != nil {
				return err
			}
		}
	case *ast.Let:
		r := env.pushBindings(n.Binds)
		if err := checkBindings(n.Binds, r); err != nil {
			return err
		}
		return checkNames(n.Body, r.at(n.Body.Pos()))
	case *ast.Tag:
		if _, err := env.findSchema(n.Module, n.Name, n.Pos(), true); err != nil {
			return err
		}
		return checkNames(n.X, env)
	case *ast.Sequence:
		for _, item := range n.Items {
			if err := checkNames(item.Value, env); err != nil {
				return err
			}
		}
	case *ast.String:
		for _, part := range n.Parts {
			if err := checkNames(part.Expr, env); err != nil {
				return err
			}
		}
	case *ast.Function:
		for _, p := range n.Params {
			if err := checkNames(p.Default, env); err != nil {
				return err
			}
		}
		return checkNames(n.Body, env)
	case *ast.Call:
		for _, a := range n.Args {
			if err := checkNames(a.Value, env); err != nil {
				return err
			}
		}
		return checkNames(n.Fn, env)
	case *ast.Field:
		return checkNames(n.X, env)
	case *ast.Index:
		return checkAll(env, n.X, n.Index)
	case *ast.Coalesce:
		return checkAll(env, n.X, n.Y)
	case *ast.Unary:
		return checkNames(n.X, env)
	case *ast.Binary:
		return checkAll(env, n.X, n.Y)
	case *ast.If:
		return checkAll(env, n.Cond, n.Then, n.Else)
	case *ast.Match:
		for _, c := range n.Cases {
			if err := caseSchema(c, env).checkType(c.Type); err != nil {
				return err
			}
			if err := checkNames(c.Value, env); err != nil {
				return err
			}
		}
		return checkAll(env, n.X, n.Else)
	case *ast.SeqComp:
		return checkAll(env, append(loopNodes(n.Loops), n.Item)...)
	case *ast.MapComp:
		return checkAll(env, append(loopNodes(n.Loops), n.Entry.Key, n.Entry.Value)...)
	}
	return nil
}

// loopNodes lists the sources and filters of a comprehension's clauses.
func loopNodes(loops []ast.Loop) []ast.Node {
	var nodes []ast.Node
	for _, l := range loops {
		nodes = append(nodes, l.Source, l.Filter)
	}
	return nodes
}

func checkAll(env *Env, nodes ...ast.Node) error {
	for _, n := range nodes {
		if err := checkNames(n, env); err != nil {
			return err
		}
	}
	return nil
}

// checkBindings checks the schemas a block declares and the values it binds,
// in the order they are written.
func checkBindings(binds []*ast.Binding, r *regions) error {
	for _, b := range binds {
		var err error
		if decl, ok := b.Value.(*ast.Schema); ok {
			err = r.schemas[b.Name].checkType(decl.Type)
		} else {
			err = checkNames(b.Value, r.at(b.Pos()))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// checkType checks the names t, which s declares, refers to.
func (s *schema) checkType(t ast.Node) error {
	switch t := t.(type) {
	case *ast.TypeRef:
		if t.Builtin() {
			return nil
		}
		_, err := s.env.findSchema(t.Module, t.Name, t.Pos(), false)
		return err
	case *ast.TypeSequence:
		return s.checkType(t.Item)
	case *ast.TypeTuple:
		for _, item := range t.Items {
			if err := s.checkType(item); err != nil {
				return err
			}
		}
	case *ast.TypeBind:
		return s.checkType(t.Type)
	case *ast.TypeUnion:
		for _, alt := range t.Alts {
			if err := s.checkType(alt); err != nil {
				return err
			}
		}
	case *ast.TypeCheck:
		if err := s.checkType(t.Type); err != nil {
			return err
		}
		return checkNames(t.Pred, s.env)
	case *ast.TypeMapping:
		if _, _, err := s.members(t, map[*ast.TypeMapping]bool{}); err != nil {
			return err
		}
		for _, m := range t.Members {
			if err := s.checkType(m.Key); err != nil {
				return err
			}
			if err := s.checkType(m.Type); err != nil {
				return err
			}
			if err := checkNames(m.Default, s.env); err != nil {
				return err
			}
		}
	}
	return nil
}
