package ruby

import (
	"reflect"

	rb "github.com/go-embedded-ruby/ruby"
	"github.com/go-numerics/optimize"
)

// This file binds optimize.Options.Constraints, the constraints of the
// :slsqp method. optimize.ConstraintSpec is a sealed interface (constraints.go:15
// of go-numerics/optimize v0.3.1) whose block form, optimize.Constraint
// (constraints.go:31), is SciPy's dictionary {'type': 'eq'|'ineq', 'fun': ...,
// 'jac': ...}; the Ruby shape follows it:
//
//	constraints: [
//	  {kind: :eq,   fun: ->(x) { x[0] + x[1] - 1 }},
//	  {kind: :ineq, fun: ->(x) { [x[0] - 0.2, 0.8 - x[0]] }, m: 2,
//	   jac: ->(x) { [[1, 0], [-1, 0]] }},
//	]
//
// type: is accepted for kind:, as SciPy spells it. fun: returns a number, an
// Array or an NDArray of m values; m: (default 1) is the number of values it
// returns, which SciPy finds by calling fun, and which the Go side must be
// told. jac: is optional (forward differences when absent) and returns the
// m×n Jacobian as an Array of rows, or an NDArray, or a flat Array, row-major.
func init() {
	converters[reflect.TypeFor[optimize.ConstraintSpec]()] = func(v any) (reflect.Value, error) {
		c, err := toConstraint(v)
		if err != nil {
			return reflect.Value{}, err
		}
		return reflect.ValueOf(c), nil
	}
}

// maxConstraintM bounds m:, which sizes Go-side buffers (m×n for a Jacobian):
// a Ruby script must not be able to ask for terabytes, nor overflow an int on
// a 32-bit build.
const maxConstraintM = 1 << 20

// constraintKeys are the keys of a constraint Hash, for the error that names
// them.
const constraintKeys = "kind (or type), fun, m, jac"

// toConstraint reads one constraint Hash into an optimize.Constraint.
func toConstraint(v any) (optimize.ConstraintSpec, error) {
	h, ok := v.(map[any]any)
	if !ok {
		return nil, typeError(v, "a constraint Hash {kind: :eq, fun: ->(x) { ... }}")
	}
	var c optimize.Constraint
	var funV, jacV rb.Value
	var haveKind, haveFun, haveJac bool
	c.M = 1
	for k, e := range h {
		name, err := toString(k)
		if err != nil {
			return nil, err
		}
		switch normalize(name) {
		case "kind", "type":
			kind, err := convert(e, reflect.TypeFor[optimize.ConstraintKind]())
			if err != nil {
				return nil, err
			}
			c.Kind, haveKind = kind.Interface().(optimize.ConstraintKind), true
		case "fun":
			if funV, haveFun = e.(rb.Value); !haveFun {
				return nil, typeError(e, "a Proc")
			}
		case "jac":
			if e == nil {
				continue
			}
			if jacV, haveJac = e.(rb.Value); !haveJac {
				return nil, typeError(e, "a Proc")
			}
		case "m":
			m, err := toInt(e)
			if err != nil {
				return nil, err
			}
			if m < 1 || m > maxConstraintM {
				return nil, argError("constraint m: must be between 1 and %d, got %d", maxConstraintM, m)
			}
			c.M = int(m)
		default:
			return nil, argError("unknown key %s for a constraint (known: %s)", name, constraintKeys)
		}
	}
	if !haveKind {
		return nil, argError("a constraint needs kind: :eq or :ineq (known keys: %s)", constraintKeys)
	}
	if !haveFun {
		return nil, argError("a constraint needs fun: a Proc of x (known keys: %s)", constraintKeys)
	}
	call, err := procCaller(funV)
	if err != nil {
		return nil, err
	}
	c.Func = constraintCallback(call, "fun")
	if haveJac {
		jcall, err := procCaller(jacV)
		if err != nil {
			return nil, err
		}
		c.Jac = constraintCallback(jcall, "jac")
	}
	return c, nil
}

// constraintCallback calls a Ruby constraint function or Jacobian with x as an
// NDArray and writes the len(out) values it returns into out: m values for
// fun, m×n for jac. Unlike the other callbacks it accepts a bare number (m is
// 1) and nested Arrays (the rows of a Jacobian); an error, or a wrong count,
// aborts the minimization (see abortOn).
func constraintCallback(call caller, what string) func(x, out []float64) {
	return func(x, out []float64) {
		r, err := call(vec(x))
		abortOn(err)
		vals, err := flatFloats(r.Go())
		abortOn(err)
		if len(vals) != len(out) {
			abortOn(argError("the constraint %s: returned %d values, expected %d", what, len(vals), len(out)))
		}
		copy(out, vals)
	}
}

// flatFloats reads a number, an Array of numbers or of Arrays (row-major) or
// an NDArray into one vector.
func flatFloats(v any) ([]float64, error) {
	if list, ok := v.([]any); ok {
		var out []float64
		for _, e := range list {
			f, err := flatFloats(e)
			if err != nil {
				return nil, err
			}
			out = append(out, f...)
		}
		return out, nil
	}
	if f, err := toFloat(v); err == nil {
		return []float64{f}, nil
	}
	return toFloats(v)
}
