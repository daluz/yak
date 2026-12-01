package stdlib

import (
	"fmt"
	"math"
	"sort"

	"github.com/daluz/yak/internal/ast"
	"github.com/daluz/yak/internal/eval"
	"github.com/daluz/yak/internal/module"
	"github.com/daluz/yak/internal/semver"
)

// The semver module reads, compares and constrains versions written in
// Semantic Versioning 2.0.0, such as "1.2.3-rc.1+build.5", optionally after a
// "v". Versions are strings, and answers keep the ones they were handed.
func init() {
	constrained := append(params("values"), optional("constraint", &ast.Null{}))
	module.Register(module.BuiltinModule{Path: "std.semver", Builtins: []*eval.Builtin{
		builtin("isValid", valueParam, semverIsValid),
		builtin("parse", valueParam, semverParse),
		builtin("compare", params("a", "b"), semverCompare),
		builtin("sort", valuesParam, semverSort),
		builtin("min", constrained, semverExtreme(-1)),
		builtin("max", constrained, semverExtreme(1)),
		builtin("bump", params("value", "part"), semverBump),
		builtin("satisfies", params("value", "constraint"), semverSatisfies),
	}})
}

func parseVersion(c call, i int) (semver.Version, error) {
	s, err := c.str(i)
	if err != nil {
		return semver.Version{}, err
	}
	v, ok := semver.Parse(s)
	if !ok {
		return semver.Version{}, c.errorf(i, "needs a version such as \"1.2.3\", found %q", s)
	}
	return v, nil
}

// parseConstraint reads s, the string of argument i, as a constraint.
func parseConstraint(c call, i int, s string) (semver.Constraint, error) {
	k, bad, ok := semver.ParseConstraint(s)
	if !ok {
		if bad == "" {
			return nil, c.errorf(i, "has an empty range in the constraint %q", s)
		}
		return nil, c.errorf(i, "cannot read %q in the constraint %q", bad, s)
	}
	return k, nil
}

// versions reads argument i as a sequence of versions, along with its items.
func versions(c call, i int) (*eval.Array, []semver.Version, error) {
	a, values, err := c.seq(i)
	if err != nil {
		return nil, nil, err
	}
	out := make([]semver.Version, len(values))
	for j, v := range values {
		s, ok := v.(eval.String)
		if !ok {
			return nil, nil, c.errorf(i, "needs a sequence of versions, found %s at index %d", v.TypeName(), j)
		}
		if out[j], ok = semver.Parse(string(s)); !ok {
			return nil, nil, c.errorf(i, "needs a sequence of versions, found %q at index %d", string(s), j)
		}
	}
	return a, out, nil
}

func semverIsValid(c call) (eval.Value, error) {
	s, err := c.str(0)
	if err != nil {
		return nil, err
	}
	_, ok := semver.Parse(s)
	return eval.Bool(ok), nil
}

func semverParse(c call) (eval.Value, error) {
	v, err := parseVersion(c, 0)
	if err != nil {
		return nil, err
	}
	pre := make([]*eval.Elem, len(v.Pre))
	for i, id := range v.Pre {
		if n, ok := semver.Number(id); ok {
			pre[i] = eval.Item(eval.Int(n))
		} else {
			pre[i] = eval.Item(eval.String(id))
		}
	}
	build := make([]*eval.Elem, len(v.Build))
	for i, id := range v.Build {
		build[i] = eval.Item(eval.String(id))
	}
	o := eval.NewObject()
	o.Set("major", false, eval.Done(eval.Int(v.Major)))
	o.Set("minor", false, eval.Done(eval.Int(v.Minor)))
	o.Set("patch", false, eval.Done(eval.Int(v.Patch)))
	o.Set("prerelease", false, eval.Done(eval.NewArray(pre)))
	o.Set("build", false, eval.Done(eval.NewArray(build)))
	return o, nil
}

func semverCompare(c call) (eval.Value, error) {
	a, err := parseVersion(c, 0)
	if err != nil {
		return nil, err
	}
	b, err := parseVersion(c, 1)
	if err != nil {
		return nil, err
	}
	return eval.Int(semver.Compare(a, b)), nil
}

func semverSort(c call) (eval.Value, error) {
	a, vs, err := versions(c, 0)
	if err != nil {
		return nil, err
	}
	order := make([]int, len(vs))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool { return semver.Compare(vs[order[i]], vs[order[j]]) < 0 })
	items := make([]*eval.Elem, len(order))
	for i, at := range order {
		items[i] = a.Items()[at]
	}
	return eval.NewArray(items), nil
}

// semverExtreme makes min or max, which answer the first of the lowest or
// highest versions, of those that meet the constraint when there is one, or
// null when none does. want is the sign of a comparison that makes a new
// version the answer.
func semverExtreme(want int) func(call) (eval.Value, error) {
	return func(c call) (eval.Value, error) {
		a, vs, err := versions(c, 0)
		if err != nil {
			return nil, err
		}
		s, constrained, err := c.optionalStr(1)
		if err != nil {
			return nil, err
		}
		var k semver.Constraint
		if constrained {
			if k, err = parseConstraint(c, 1, s); err != nil {
				return nil, err
			}
		}
		best := -1
		for i, v := range vs {
			if constrained && !k.Allows(v) {
				continue
			}
			if best < 0 || semver.Compare(v, vs[best])*want > 0 {
				best = i
			}
		}
		switch {
		case best >= 0:
			return a.Items()[best].Value.Value()
		case constrained:
			return eval.Null{}, nil
		}
		return nil, c.errorf(0, "needs a sequence with at least one item")
	}
}

// semverBump answers the next release that changes part. A prerelease whose
// lower parts are zero already comes before that release, so the release is
// the prerelease without its prerelease.
func semverBump(c call) (eval.Value, error) {
	v, err := parseVersion(c, 0)
	if err != nil {
		return nil, err
	}
	part, err := c.str(1)
	if err != nil {
		return nil, err
	}
	k := map[string]int{"major": 0, "minor": 1, "patch": 2}
	at, ok := k[part]
	if !ok {
		return nil, c.errorf(1, "needs \"major\", \"minor\" or \"patch\", found %q", part)
	}
	parts := v.Parts()
	lowerZero := true
	for _, n := range parts[at+1:] {
		lowerZero = lowerZero && *n == 0
		*n = 0
	}
	if len(v.Pre) == 0 || !lowerZero {
		if *parts[at] == math.MaxInt64 {
			return nil, c.errorf(0, "cannot bump the %s part past %d", part, int64(math.MaxInt64))
		}
		*parts[at]++
	}
	prefix := ""
	if v.Prefixed {
		prefix = "v"
	}
	return eval.String(fmt.Sprintf("%s%d.%d.%d", prefix, v.Major, v.Minor, v.Patch)), nil
}

func semverSatisfies(c call) (eval.Value, error) {
	v, err := parseVersion(c, 0)
	if err != nil {
		return nil, err
	}
	s, err := c.str(1)
	if err != nil {
		return nil, err
	}
	k, err := parseConstraint(c, 1, s)
	if err != nil {
		return nil, err
	}
	return eval.Bool(k.Allows(v)), nil
}
