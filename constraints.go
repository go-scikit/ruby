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

// maxConstraintM bounds m: alone; the memory is m×n per constraint, bounded
// once n is known by checkConstraintCells (maxConstraintCells).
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
			if haveKind {
				return nil, argError("a constraint takes kind: or type:, not both (they are the same key)")
			}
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
		rowLen := 0
		if what == "jac" {
			rowLen = len(x)
		}
		vals, err := flatFloats(r.Go(), rowLen)
		abortOn(err)
		if len(vals) != len(out) {
			abortOn(argError("the constraint %s: returned %d values, expected %d", what, len(vals), len(out)))
		}
		copy(out, vals)
	}
}

// flatFloats reads a number, an Array of numbers or of Arrays (row-major) or
// an NDArray into one vector.
//
// The nesting is bounded by construction, not by a depth counter: a number, a
// row, or an Array of rows, so a self-containing Array is a TypeError, never
// a stack overflow. When rowLen > 0 every row of an Array of rows must have
// exactly rowLen values (a Jacobian row has n).
func flatFloats(v any, rowLen int) ([]float64, error) {
	list, ok := v.([]any)
	if !ok {
		if f, err := toFloat(v); err == nil {
			return []float64{f}, nil
		}
		return toFloats(v)
	}
	var out []float64
	var scalars, rows bool // an Array is all numbers or all rows, never both
	for _, e := range list {
		if f, err := toFloat(e); err == nil {
			scalars = true
			out = append(out, f)
		} else {
			rows = true
			row, err := toFloats(e)
			if err != nil {
				return nil, err
			}
			out = append(out, row...)
			if rowLen > 0 && len(row) != rowLen {
				return nil, argError("the constraint jac: has a row of %d values, expected %d", len(row), rowLen)
			}
		}
		if scalars && rows {
			return nil, argError("a constraint returned an Array mixing numbers and rows: give all numbers or all rows")
		}
	}
	return out, nil
}

// maxConstraintCells bounds the Go-side Jacobian buffers of a minimization:
// the optimizer allocates a row-major m×n block per constraint (and one of
// the largest m by n), so the sum of m×n over the constraints is what costs
// memory. The optimizer holds two such buffers (the Jacobian block and its
// copy), so 2^25 float64s, 256 MiB each, is about 520 MiB in all.
const maxConstraintCells = 1 << 25

// checkConstraintCells refuses constraints whose Jacobians would need more
// than maxConstraintCells values for n variables. Each product is checked by
// division before it is formed, so nothing overflows, 32-bit builds included.
func checkConstraintCells(specs []optimize.ConstraintSpec, n int) error {
	total := 0
	for _, s := range specs {
		m := s.(optimize.Constraint).M // toConstraint builds only Constraints
		if n > 0 && m > maxConstraintCells/n {
			return argError("constraint m: %d with %d variables is over the %d-value limit on a Jacobian", m, n, maxConstraintCells)
		}
		total += m * n // m*n <= 2^26, and total stays <= 2^26 after the check below
		if total > maxConstraintCells {
			return argError("the constraints need %d Jacobian values for %d variables, over the %d-value limit", total, n, maxConstraintCells)
		}
	}
	return nil
}
