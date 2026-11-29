package ruby

import (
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
