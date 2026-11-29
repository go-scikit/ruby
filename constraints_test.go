package ruby

import (
	"math"
	"testing"

	nd "github.com/go-ndarray/ndarray"
	"github.com/go-numerics/optimize"
)

func near(t *testing.T, what string, got any, want ...float64) {
	t.Helper()
	a, ok := got.(*nd.Array)
	if !ok {
		t.Fatalf("%s: %#v, not an NDArray", what, got)
	}
	g := arrayFloats(a)
	if len(g) != len(want) {
		t.Fatalf("%s = %v, want %v", what, g, want)
	}
	for i := range want {
		if math.Abs(g[i]-want[i]) > 1e-6 {
			t.Errorf("%s = %v, want %v", what, g, want)
		}
	}
}

// min x²+y² s.t. x+y = 1 is (1/2, 1/2); the multiplier is |∇f|/|∇c| = 1 (the
// gradient of the objective, (1, 1), is the multiplier times (1, 1)).
func TestSLSQPEqualityConstraint(t *testing.T) {
	in := newInterp(t)
	src := `Optimize.minimize([2.0, -1.0], method: :slsqp,
	  constraints: [{kind: :eq, fun: ->(x) { x[0] + x[1] - 1 }}]) { |x| x[0]**2 + x[1]**2 }`
	near(t, "x", eval(t, in, "("+src+").x"), 0.5, 0.5)
	m := eval(t, in, "("+src+").multipliers").(*nd.Array)
	if got := arrayFloats(m); len(got) != 1 || math.Abs(math.Abs(got[0])-1) > 1e-6 {
		t.Errorf("multipliers = %v, want ±1", got)
	}
	// SciPy's spelling, type:, a Jacobian as an Array of rows, and the same
	// result as the Go API with the same problem.
	want := must[*optimize.Result](t)(optimize.Minimize(
		optimize.Problem{Func: func(x []float64) float64 { return x[0]*x[0] + x[1]*x[1] }},
		[]float64{2, -1}, optimize.SLSQP, &optimize.Options{Constraints: []optimize.ConstraintSpec{
			optimize.Constraint{Kind: optimize.Eq, M: 1, Func: func(x, c []float64) { c[0] = x[0] + x[1] - 1 }},
		}}))
	check(t, in, `Optimize.minimize([2.0, -1.0], method: :slsqp,
	  constraints: [{type: 'eq', fun: ->(x) { x[0] + x[1] - 1 }}]) { |x| x[0]**2 + x[1]**2 }.multipliers`, vec(want.Multipliers))
	near(t, "x with jac", eval(t, in, `Optimize.minimize([2.0, -1.0], method: :slsqp,
	  constraints: [{type: :eq, fun: ->(x) { [x[0] + x[1] - 1] }, jac: ->(x) { [[1, 1]] }}]) { |x| x[0]**2 + x[1]**2 }.x`), 0.5, 0.5)
}

// min x²+y² s.t. x >= 1 is (1, 0), with multiplier 2: ∇f = (2, 0) = 2·∇c.
// The block form: two inequalities from one function, m: 2, with a flat
// row-major Jacobian and an NDArray result.
func TestSLSQPInequalityConstraints(t *testing.T) {
	in := newInterp(t)
	near(t, "x", eval(t, in, `Optimize.minimize([3.0, 3.0], method: :slsqp,
	  constraints: [{kind: :ineq, fun: ->(x) { x[0] - 1 }}]) { |x| x[0]**2 + x[1]**2 }.x`), 1, 0)
	near(t, "multipliers", eval(t, in, `Optimize.minimize([3.0, 3.0], method: :slsqp,
	  constraints: [{kind: :ineq, fun: ->(x) { x[0] - 1 }}]) { |x| x[0]**2 + x[1]**2 }.multipliers`), 2)
	// 1 <= x <= 2 and y free: the lower bound is active.
	res := `Optimize.minimize([1.5, 3.0], method: :slsqp, constraints: [
	  {kind: :ineq, m: 2, fun: ->(x) { [x[0] - 1, 2 - x[0]] }, jac: ->(x) { [1, 0, -1, 0] }}
	]) { |x| x[0]**2 + x[1]**2 }`
	near(t, "x", eval(t, in, "("+res+").x"), 1, 0)
	near(t, "multipliers", eval(t, in, "("+res+").multipliers"), 2, 0)
}

// Equality and inequality constraints together, and constraints with bounds.
func TestSLSQPMixedConstraints(t *testing.T) {
	in := newInterp(t)
	// x + y = 1, x >= 0.8: the inequality is active at (0.8, 0.2).
	near(t, "x", eval(t, in, `Optimize.minimize([0.9, 0.1], method: :slsqp, constraints: [
	  {kind: :eq, fun: ->(x) { x[0] + x[1] - 1 }},
	  {kind: :ineq, fun: ->(x) { x[0] - 0.8 }},
	]) { |x| x[0]**2 + x[1]**2 }.x`), 0.8, 0.2)
	near(t, "x with bounds", eval(t, in, `Optimize.minimize([0.9, 0.1], method: :slsqp, bounds: [[0, 1], [0, 1]],
	  constraints: [{kind: :eq, fun: ->(x) { x[0] + x[1] - 1 }}]) { |x| x[0]**2 + x[1]**2 }.x`), 0.5, 0.5)
}

func TestConstraintErrors(t *testing.T) {
	in := newInterp(t)
	const obj = ") { |x| x[0]**2 }"
	cons := func(c string) string {
		return "Optimize.minimize([1.0], method: :slsqp, constraints: [" + c + "]" + obj
	}
	for _, c := range []struct{ src, class, msg string }{
		{cons(`{kind: :weird, fun: ->(x) { x[0] }}`), "ArgumentError", `unknown constraint_kind "weird"`},
		{cons(`{kind: 3, fun: ->(x) { x[0] }}`), "TypeError", "Symbol"},
		{cons(`{kind: :eq}`), "ArgumentError", "needs fun:"},
		{cons(`{fun: ->(x) { x[0] }}`), "ArgumentError", "needs kind:"},
		{cons(`{}`), "ArgumentError", "needs kind:"},
		{cons(`{kind: :eq, fun: 3}`), "TypeError", "Proc"},
		{cons(`{kind: :eq, fun: Object.new}`), "TypeError", "Proc"},
		{cons(`{kind: :eq, fun: ->(x) { x[0] }, jac: 3}`), "TypeError", "Proc"},
		{cons(`{kind: :eq, fun: ->(x) { x[0] }, jac: Object.new}`), "TypeError", "Proc"},
		{cons(`{kind: :eq, fun: ->(x) { x[0] }, m: 0}`), "ArgumentError", "must be between 1 and"},
		{cons(`{kind: :eq, fun: ->(x) { x[0] }, m: 4611686018427387904}`), "ArgumentError", "must be between 1 and"},
		{cons(`{kind: :eq, fun: ->(x) { x[0] }, m: 1.5}`), "TypeError", "Integer"},
		{cons(`{kind: :eq, fun: ->(x) { x[0] }, bogus: 1}`), "ArgumentError", "unknown key bogus"},
		{cons(`{1 => 2}`), "TypeError", "String"},
		{cons(`3`), "TypeError", "constraint Hash"},
		{cons(`{kind: :eq, fun: ->(x) { [x[0], 1] }}`), "ArgumentError", "returned 2 values, expected 1"},
		{cons(`{kind: :eq, fun: ->(x) { "a" }}`), "TypeError", "Array of Floats"},
		{cons(`{kind: :eq, fun: ->(x) { [["a"]] }}`), "TypeError", "Float"},
		{cons(`{kind: :eq, fun: ->(x) { raise "boom" }}`), "RuntimeError", "boom"},
		{cons(`{kind: :eq, fun: ->(x) { x[0] }, jac: ->(x) { [1, 2] }}`), "ArgumentError", "jac: returned 2 values, expected 1"},
		{"Optimize.minimize([1.0], method: :slsqp, constraints: 3" + obj, "TypeError", "Array"},
	} {
		evalErr(t, in, c.src, c.class, c.msg)
	}
}
