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
		`str.isin(ARG)`,
	} {
		for arg, msg := range map[string]string{
			"cyc": "containing itself", "deep": "nested more than 64 levels", "[cyc, 1]": "containing itself",
		} {
			src := strings.ReplaceAll(call, "ARG", arg)
			evalErr(t, in, src, "ArgumentError", msg)
		}
	}
}

// A column holds scalars (go-dataframe refuses a []any), so a map/apply block
// returning an Array is refused at the first row it returns one, naming the
// row, before any conversion: 200k rows of a big Array stay small, not
// seconds and GiB.
func TestMapAndApplyRefuseAnArrayResultBeforeConverting(t *testing.T) {
	defer debug.SetMemoryLimit(debug.SetMemoryLimit(1 << 30))
	in := newInterp(t)
	eval(t, in, `cyc = []; cyc << cyc
deep = 0; 70.times { deep = [deep] }
b = (1..64).to_a
big = DataFrame::Series.new((1..20_000).to_a)
bigdf = DataFrame.new(x: (1..20_000).to_a)
h = {}; 1000.times { |i| h[i] = i }
df = DataFrame.new(x: [1, 2], y: [3, 4])
s = DataFrame::Series.new([1, 2, 3])`)
	for _, src := range []string{`s.map { cyc }`, `s.map { deep }`, `s.map { [cyc, 1] }`, `s.map { [1] }`, `df.apply { cyc }`, `df.apply { [1] }`} {
		evalErr(t, in, src, "ArgumentError", "returned an object of class Array for row 0")
	}
	evalErr(t, in, `s.map { |x| x == 2 ? [x] : x }`, "ArgumentError", "returned an object of class Array for row 1")
	evalErr(t, in, `s.map { h }`, "ArgumentError", "returned an object of class Hash for row 0")
	evalErr(t, in, `df.apply { h }`, "ArgumentError", "returned an object of class Hash for row 0")
	evalErr(t, in, `s.map { s }`, "ArgumentError", "for row 0")
	evalErr(t, in, `s.map { Object.new }`, "ArgumentError", "returned an object of class Object for row 0")
	for _, src := range []string{`big.map { b }`, `big.map { h }`, `bigdf.apply { h }`, `big.map { big }`} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		evalErr(t, in, src, "ArgumentError", "for row 0")
		runtime.ReadMemStats(&after)
		if got := after.TotalAlloc - before.TotalAlloc; got > 16<<20 {
			t.Errorf("refusing %s allocated %d MiB, want under 16", src, got>>20)
		}
	}
	// Scalar, nil, Symbol and Time results still map.
	eval(t, in, `raise "bad" unless s.map { |x| x * 2 }.to_a == [2, 4, 6]
raise "bad" unless s.map { |x| x == 2 ? nil : x }.to_a == [1, nil, 3]
raise "bad" unless s.map { |x| x.odd? }.to_a == [true, false, true]
raise "bad" unless s.map { |x| x * 1.5 }.to_a == [1.5, 3.0, 4.5]
raise "bad" unless s.map { |x| :a }.to_a == ["a", "a", "a"]
raise "bad" unless s.map { |x| x.to_s }.to_a == ["1", "2", "3"]
s.map { |x| Time.at(x) }`)
}

// An Array shared at several places is converted once: 21 doublings are 2^21
// leaves from a few dozen objects, and a call that converts it once per key or
// row (query keywords, Series#map, DataFrame.new) must stay small however many
// keys or rows there are. The allocation is measured, whatever the outcome.
func TestDataFrameSharedArraysAreConvertedOnce(t *testing.T) {
	defer debug.SetMemoryLimit(debug.SetMemoryLimit(1 << 30))
	in := newInterp(t)
	eval(t, in, `a = 1; 21.times { a = [a, a] }
kw = {}; 8.times { |i| kw[:"k#{i}"] = a }
df = DataFrame.new(x: [1, 2])
s8 = DataFrame::Series.new((1..8).to_a)`)
	for _, src := range []string{
		`DataFrame::Series.new([a])`,
		`df.query("x > 0", **kw)`,
		`s8.map { a }`,
		`DataFrame.new(**kw)`,
	} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, _ = in.Eval(src, "test.rb", 1) // an error or a value: only the allocation is asserted
		runtime.ReadMemStats(&after)
		if got := after.TotalAlloc - before.TotalAlloc; got > 64<<20 {
			t.Errorf("%s allocated %d MiB, want under 64", src, got>>20)
		}
	}
	// A flat column of ordinary size converts: there is no amplification.
	eval(t, in, `DataFrame::Series.new((1..4_200_000).to_a)`)
}

// Sharing is by identity: one conversion for a repeated Array, one result
// reused, and a cycle (an Array met again while in progress) refused.
func TestDfValueMemoizesByIdentity(t *testing.T) {
	inner := []any{1, 2}
	got, err := dfValue([]any{inner, inner, []any{}, []any{}})
	if err != nil {
		t.Fatal(err)
	}
	l := got.([]any)
	if &l[0].([]any)[0] != &l[1].([]any)[0] {
		t.Error("a shared Array was converted twice")
	}
	cyc := make([]any, 1)
	cyc[0] = cyc
	if _, err := dfValue(cyc); err == nil || !strings.Contains(err.Error(), "containing itself") {
		t.Errorf("cycle: %v", err)
	}
}

// The depth limit is exact: dfMaxDepth levels convert, one more is refused.
func TestDfValueDepthIsExact(t *testing.T) {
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
}
