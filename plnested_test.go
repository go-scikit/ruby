package ruby

import (
	"runtime/debug"
	"testing"
)

// A self-containing Array has no end to its shape, and a shared one is walked
// at every place it appears: both are an ArgumentError, with memory bounded,
// never a loop that grows until the host dies.
func TestPlotNestedArraysAreBounded(t *testing.T) {
	defer debug.SetMemoryLimit(debug.SetMemoryLimit(512 << 20))
	defer func(n int) { plMaxElems = n }(plMaxElems)
	plMaxElems = 1 << 16 // the walk of wide stops here, not after 2^25 numbers
	in := newInterp(t)
	eval(t, in, `fig, ax = Plot.subplots
cyc = []; cyc << cyc
cyc2 = []; cyc2 << [cyc2, cyc2]
deep = 1; 70.times { deep = [deep] }
wide = 1; 30.times { wide = [wide, wide] }`)
	evalErr(t, in, `ax.imshow(cyc)`, "ArgumentError", "nested more than 64 levels")
	evalErr(t, in, `ax.imshow(cyc2)`, "ArgumentError", "nested more than 64 levels")
	evalErr(t, in, `ax.plot([cyc])`, "ArgumentError", "nested more than 64 levels")
	evalErr(t, in, `ax.imshow(deep)`, "ArgumentError", "nested more than 64 levels")
	evalErr(t, in, `ax.imshow(wide)`, "ArgumentError", "more than 65536 numbers")
}

// The limits are exact: plMaxDepth levels and plMaxElems numbers convert, one
// more of either is refused.
func TestPlNestedLimitsAreExact(t *testing.T) {
	if plMaxElems != 1<<25 {
		t.Fatalf("plMaxElems = %d, want 2^25 (a 4096x4096 image must convert)", plMaxElems)
	}
	defer func(n int) { plMaxElems = n }(plMaxElems)
	plMaxElems = 1 << 12 // the exact edge, without building 2^25 values
	nest := func(n int) []any {
		a := []any{1.0}
		for ; n > 1; n-- {
			a = []any{a}
		}
		return a
	}
	if _, err := plNested(nest(plMaxDepth)); err != nil {
		t.Errorf("%d levels: %v", plMaxDepth, err)
	}
	if _, err := plNested(nest(plMaxDepth + 1)); err == nil {
		t.Errorf("%d levels converted", plMaxDepth+1)
	}
	row := func(n int) []any {
		r := make([]any, n)
		for i := range r {
			r[i] = 1.0
		}
		return r
	}
	if _, err := plNested([]any{row(plMaxElems)}); err != nil {
		t.Errorf("%d numbers: %v", plMaxElems, err)
	}
	if _, err := plNested([]any{row(plMaxElems + 1)}); err == nil {
		t.Errorf("%d numbers converted", plMaxElems+1)
	}
}
