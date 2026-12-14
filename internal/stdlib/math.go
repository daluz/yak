package stdlib

import (
	"math"

	"github.com/daluz/yak/internal/ast"
	"github.com/daluz/yak/internal/eval"
	"github.com/daluz/yak/internal/module"
)

// The math module rounds numbers and takes their absolute value.
func init() {
	module.Register(module.BuiltinModule{Path: "std.math", Builtins: []*eval.Builtin{
		builtin("abs", valueParam, abs),
		builtin("floor", valueParam, rounding(math.Floor)),
		builtin("ceil", valueParam, rounding(math.Ceil)),
		builtin("round", append(params("value"), optional("digits", &ast.Null{})), round),
	}})
}

// round rounds to an integer, or a float to digits places after the point
// when digits is given, answering a float as Python does.
func round(c call) (eval.Value, error) {
	d, err := c.value(1)
	if err != nil {
		return nil, err
	}
	if _, none := d.(eval.Null); none {
		return rounding(math.Round)(c)
	}
	digits, err := c.count(1)
	if err != nil {
		return nil, err
	}
	v, err := c.number(0)
	if err != nil {
		return nil, err
	}
	if f, ok := v.(eval.Float); ok {
		scale := math.Pow(10, float64(digits))
		// At 2^52 a float has no fractional bits left. Dividing back
		// after scaling can only introduce rounding error.
		scaled := float64(f) * scale
		if math.IsInf(scale, 0) || math.Abs(scaled) >= 1<<52 {
			return f, nil
		}
		return eval.Float(math.Round(scaled) / scale), nil
	}
	return v, nil
}

func abs(c call) (eval.Value, error) {
	v, err := c.number(0)
	if err != nil {
		return nil, err
	}
	switch t := v.(type) {
	case eval.Int:
		if t == math.MinInt64 {
			return nil, c.errorf(0, "of %d is too large for an integer", int64(t))
		}
		return eval.Int(max(t, -t)), nil
	default:
		return eval.Float(math.Abs(float64(t.(eval.Float)))), nil
	}
}

// rounding makes a built-in that rounds a float to an integer with fn. round
// takes halves away from zero.
func rounding(fn func(float64) float64) func(call) (eval.Value, error) {
	return func(c call) (eval.Value, error) {
		v, err := c.number(0)
		if err != nil {
			return nil, err
		}
		f, ok := v.(eval.Float)
		if !ok {
			return v, nil
		}
		return c.wholeInt(0, fn(float64(f)))
	}
}
