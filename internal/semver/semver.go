// Package semver reads, orders and constrains versions written in Semantic
// Versioning 2.0.0, such as "1.2.3-rc.1+build.5", optionally after a "v".
package semver

import (
	"cmp"
	"math"
	"strconv"
	"strings"
)

// Version is a version as it was read.
type Version struct {
	Prefixed            bool
	Major, Minor, Patch int64
	Pre, Build          []string
}

// Parts answers the major, minor and patch parts, to read or to set.
func (v *Version) Parts() [3]*int64 { return [3]*int64{&v.Major, &v.Minor, &v.Patch} }

// Parse reads s as a version.
func Parse(s string) (Version, bool) {
	var v Version
	s, v.Prefixed = strings.CutPrefix(s, "v")
	s, build, hasBuild := strings.Cut(s, "+")
	s, pre, hasPre := strings.Cut(s, "-")
	core := strings.Split(s, ".")
	if len(core) != 3 {
		return v, false
	}
	for i, n := range v.Parts() {
		var ok bool
		if *n, ok = Number(core[i]); !ok {
			return v, false
		}
	}
	if hasPre {
		v.Pre = strings.Split(pre, ".")
		for _, id := range v.Pre {
			if !isIdentifier(id) {
				return v, false
			}
			if _, ok := Number(id); isDigits(id) && !ok {
				return v, false
			}
		}
	}
	if hasBuild {
		v.Build = strings.Split(build, ".")
		for _, id := range v.Build {
			if !isIdentifier(id) {
				return v, false
			}
		}
	}
	return v, true
}

// Number reads a numeric part, which has no leading zeros and has to fit in
// an integer.
func Number(s string) (int64, bool) {
	if !isDigits(s) || len(s) > 1 && s[0] == '0' {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

func isIdentifier(s string) bool {
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '-') {
			return false
		}
	}
	return s != ""
}

// Compare orders versions by precedence, which leaves out the "v" and the
// build metadata. A prerelease comes before its release.
func Compare(a, b Version) int {
	if c := cmp.Or(cmp.Compare(a.Major, b.Major), cmp.Compare(a.Minor, b.Minor), cmp.Compare(a.Patch, b.Patch)); c != 0 {
		return c
	}
	if len(a.Pre) == 0 || len(b.Pre) == 0 {
		return cmp.Compare(len(b.Pre), len(a.Pre))
	}
	for i := 0; i < len(a.Pre) && i < len(b.Pre); i++ {
		if c := compareIdentifiers(a.Pre[i], b.Pre[i]); c != 0 {
			return c
		}
	}
	return cmp.Compare(len(a.Pre), len(b.Pre))
}

// compareIdentifiers puts numeric identifiers, by value, before the others,
// which are in ASCII order.
func compareIdentifiers(x, y string) int {
	xn, yn := isDigits(x), isDigits(y)
	switch {
	case xn && yn:
		return cmp.Or(cmp.Compare(len(x), len(y)), strings.Compare(x, y))
	case xn:
		return -1
	case yn:
		return 1
	}
	return strings.Compare(x, y)
}

func sameRelease(a, b Version) bool {
	return a.Major == b.Major && a.Minor == b.Minor && a.Patch == b.Patch
}

type comparator struct {
	op string
	v  Version
}

// Constraint is a choice of ranges, each of which a version meets when it
// meets all of its comparators.
type Constraint [][]comparator

// ParseConstraint reads s, or answers the comparator it cannot read, which
// is empty for a range with none.
func ParseConstraint(s string) (Constraint, string, bool) {
	var out Constraint
	for _, alt := range strings.Split(s, "||") {
		fields := strings.Fields(strings.ReplaceAll(alt, ",", " "))
		if len(fields) == 0 {
			return nil, "", false
		}
		group := []comparator{}
		for i := 0; i < len(fields); i++ {
			f := fields[i]
			if strings.TrimLeft(f, "<>=!~^") == "" && i+1 < len(fields) {
				i++
				f += fields[i]
			}
			cs, ok := readComparator(f)
			if !ok {
				return nil, f, false
			}
			group = append(group, cs...)
		}
		out = append(out, group)
	}
	return out, "", true
}

// partial is a version that may leave out its minor and patch parts, or write
// them as "x", "X" or "*". The parts left out are zero.
type partial struct {
	v Version
	n int // how many of the major, minor and patch parts it has
}

func readPartial(s string) (partial, bool) {
	if v, ok := Parse(s); ok {
		return partial{v, 3}, true
	}
	var p partial
	s, p.v.Prefixed = strings.CutPrefix(s, "v")
	parts := strings.Split(s, ".")
	if len(parts) > 3 {
		return p, false
	}
	for i, part := range parts {
		if part == "*" || part == "x" || part == "X" {
			for _, rest := range parts[i+1:] {
				if rest != "*" && rest != "x" && rest != "X" {
					return p, false
				}
			}
			return p, true
		}
		n, ok := Number(part)
		if !ok {
			return p, false
		}
		*p.v.Parts()[i] = n
		p.n++
	}
	return p, true
}

// below answers the comparator for the versions below the next release that
// changes one of the first k parts of p, or none when there is no such
// release, either because k is 0 or because that part cannot grow.
func below(p partial, k int) []comparator {
	if k == 0 {
		return nil
	}
	next := Version{}
	parts := next.Parts()
	for i := 0; i < k; i++ {
		*parts[i] = *p.v.Parts()[i]
	}
	if *parts[k-1] == math.MaxInt64 {
		return nil
	}
	*parts[k-1]++
	return []comparator{{"<", next}}
}

func readComparator(s string) ([]comparator, bool) {
	op := s[:len(s)-len(strings.TrimLeft(s, "<>=!~^"))]
	p, ok := readPartial(s[len(op):])
	if !ok {
		return nil, false
	}
	atLeast := []comparator{{">=", p.v}}
	if p.n == 0 {
		switch op {
		case "", "=", ">=", "<=", "~", "^":
			return nil, true
		}
		return nil, false
	}
	switch op {
	case "", "=":
		if p.n == 3 {
			return []comparator{{"=", p.v}}, true
		}
		return append(atLeast, below(p, p.n)...), true
	case "!=":
		return []comparator{{"!=", p.v}}, p.n == 3
	case ">", "<=":
		if p.n == 3 {
			return []comparator{{op, p.v}}, true
		}
		if op == "<=" {
			return below(p, p.n), true
		}
		up := below(p, p.n)
		if up == nil {
			return []comparator{{">", p.v}, {"<", p.v}}, true
		}
		return []comparator{{">=", up[0].v}}, true
	case ">=", "<":
		return []comparator{{op, p.v}}, true
	case "~":
		return append(atLeast, below(p, min(p.n, 2))...), true
	case "^":
		k := 3
		switch {
		case p.v.Major > 0 || p.n == 1:
			k = 1
		case p.v.Minor > 0 || p.n == 2:
			k = 2
		}
		return append(atLeast, below(p, k)...), true
	}
	return nil, false
}

// Allows answers whether v meets the constraint. A prerelease meets a range
// only when one of its comparators names a prerelease of the same release.
func (c Constraint) Allows(v Version) bool {
	for _, group := range c {
		named := len(v.Pre) == 0
		met := true
		for _, k := range group {
			d := Compare(v, k.v)
			switch k.op {
			case "=":
				met = d == 0
			case "!=":
				met = d != 0
			case ">":
				met = d > 0
			case ">=":
				met = d >= 0
			case "<":
				met = d < 0
			case "<=":
				met = d <= 0
			}
			if !met {
				break
			}
			if k.op != "!=" && len(k.v.Pre) > 0 && sameRelease(v, k.v) {
				named = true
			}
		}
		if met && named {
			return true
		}
	}
	return false
}
