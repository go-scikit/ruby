package ruby

import (
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
)

// dfValue recurses over Arrays: a self-containing one, or one nested too deep,
// is an ArgumentError from every entry point that reaches it, never a stack
// overflow (which kills the host, recover or not).
func TestDataFrameNestedArraysAreRefused(t *testing.T) {
	in := newInterp(t)
	eval(t, in, `cyc = []; cyc << cyc
deep = 0; 70.times { deep = [deep] }
df = DataFrame.new(x: [1, 2], y: ["a", "b"])
s = DataFrame::Series.new([1, 2], name: "s")
str = DataFrame::Series.new(["Lyon", "Rome"])`)
	// A label Range's ends are values too; Array ends compare in Ruby, so a
	// too-deep one reaches dfValue (a cyclic one is not built: comparing it
	// is the interpreter's affair).
	eval(t, in, `deep2 = [deep]`)
	evalErr(t, in, `df.loc(deep..deep2)`, "ArgumentError", "nested more than 64 levels")
	evalErr(t, in, `df.loc([1]..deep)`, "ArgumentError", "nested more than 64 levels")
	// Only the begin is too deep: Arrays of different nesting still compare.
	eval(t, in, `mk = ->(n) { a = []; n.times { a = [a] }; a }`)
	evalErr(t, in, `df.loc(mk[70]..mk[60])`, "ArgumentError", "nested more than 64 levels")
	for _, call := range []string{
		`DataFrame.new(x: ARG)`,
		`DataFrame.new("x" => ARG)`,
		`DataFrame::Series.new(ARG)`,
		`DataFrame::Series.new([1, 2], index: ARG)`,
		`DataFrame::Index.new(ARG)`,
		`df.fillna(ARG)`,
		`df.fillna(x: ARG)`,
		`df.fillna("x" => ARG)`,
		`df.query("x > 0", v: ARG)`,
		`df.loc(ARG)`,
		`df.loc(ARG, ["x"])`,
		`s.loc(ARG)`,
		`s.map { ARG }`,
		`df.apply { ARG }`,
		`str.isin(ARG)`,
	} {
		for _, arg := range []string{"cyc", "deep", "[cyc, 1]"} {
			src := strings.ReplaceAll(call, "ARG", arg)
			evalErr(t, in, src, "ArgumentError", "nested more than 64 levels")
		}
	}
}

// An Array shared at several places is copied at each: 22 doublings are 2^22
// leaves from a few dozen objects, and the copies of the copies of ... must be
// refused by the element budget, with the allocation bounded, not performed.
func TestDataFrameSharedArraysAreBounded(t *testing.T) {
	defer debug.SetMemoryLimit(debug.SetMemoryLimit(1 << 30))
	in := newInterp(t)
	eval(t, in, `a = 1; 22.times { a = [a, a] }
b = 1; 40.times { b = [b, b] }`)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	evalErr(t, in, `DataFrame::Series.new([a])`, "ArgumentError", "elements in all")
	evalErr(t, in, `DataFrame::Series.new([b])`, "ArgumentError", "elements in all")
	runtime.ReadMemStats(&after)
	if got := after.TotalAlloc - before.TotalAlloc; got > 256<<20 {
		t.Fatalf("refusing allocated %d MiB, want under 256", got>>20)
	}
	// Just under the budget still converts.
	eval(t, in, `DataFrame::Series.new((1..4_000_000).to_a)`)
	evalErr(t, in, `DataFrame::Series.new((1..4_200_000).to_a)`, "ArgumentError", "elements in all")
}

// The limits are exact: dfMaxDepth levels and dfMaxElems elements convert, one
// more of either is refused.
func TestDfValueLimitsAreExact(t *testing.T) {
	nest := func(n int) any {
		var a any = 1
		for ; n > 0; n-- {
			a = []any{a}
		}
		return a
	}
	if _, err := dfValue(nest(dfMaxDepth)); err != nil {
		t.Errorf("%d levels: %v", dfMaxDepth, err)
	}
	if _, err := dfValue(nest(dfMaxDepth + 1)); err == nil {
		t.Errorf("%d levels converted", dfMaxDepth+1)
	}
	if _, err := dfValue(make([]any, dfMaxElems)); err != nil {
		t.Errorf("%d elements: %v", dfMaxElems, err)
	}
	if _, err := dfValue(make([]any, dfMaxElems+1)); err == nil {
		t.Errorf("%d elements converted", dfMaxElems+1)
	}
}
