package emit

import (
	"testing"

	"github.com/gada-lang/gada/compiler/internal/ir"
)

// TestShadowingDefineReadsOuterVariable is the regression for
// `x := x + 1` (and `v, ok := f(v)`, `if x := x*2`) in an inner scope:
// the initialiser must read the outer x (review-tranche1, finding 2).
func TestShadowingDefineReadsOuterVariable(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
type Pt struct{ A, B int }
func sw(p Pt) (q Pt, ok int) {
	q.A = p.B
	ok = 1
	return
}
var g = 5
func head() {
	g := g + 1
	println(g)
}
func named() (q Pt, n int) {
	a := q.A + 1
	n = a
	return
}
func main() {
	x := 1
	if x > 0 {
		X := x + 10
		println(X)
	}
	if x := x * 2; x > 1 {
		println(x)
	}
	v := Pt{A: 1}
	if true {
		v, ok := sw(v)
		println(v.A, ok)
	}
	println(v.A)
}`)
	wantInOrder(t, out,
		"procedure Head is",
		"begin",
		"Gada_Shadow_1 : Integer := G + 1;",
		"G renames Gada_Shadow_1;",
		"procedure Named",
		"Q := Pt'(A => 0, B => 0);",
		"A : Integer := Q.A + 1;",
		"Gada_Shadow_2 : Integer := X + 10;",
		"X renames Gada_Shadow_2;",
		"Gada_Shadow_3 : Integer := X * 2;",
		"X renames Gada_Shadow_3;",
		"if X > 1 then",
		"Gada_Shadow_4 : Pt",
		"Sw (V, Gada_Shadow_4, Gada_Shadow_5);",
		"V renames Gada_Shadow_4;",
		"Ok renames Gada_Shadow_5;")
}

func TestDefinesShadow(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		a    *ir.Assign
		want bool
	}{
		{&ir.Assign{Define: true, LHS: []ir.Expr{idn("x")}, RHS: []ir.Expr{idn("X")}}, true},
		{&ir.Assign{Define: true, LHS: []ir.Expr{idn("x")}, RHS: []ir.Expr{idn("y")}}, false},
		{&ir.Assign{Define: false, LHS: []ir.Expr{idn("x")}, RHS: []ir.Expr{idn("x")}}, false},
		{&ir.Assign{Define: true, LHS: []ir.Expr{idn("_")}, RHS: []ir.Expr{idn("_")}}, false},
		{&ir.Assign{Define: true, LHS: []ir.Expr{idn("x"), idn("e")}, Redeclared: []bool{false, true},
			RHS: []ir.Expr{&ir.Call{Fun: idn("f"), Args: []ir.Expr{idn("e")}}}}, false},
		{&ir.Assign{Define: true, LHS: []ir.Expr{idn("c")},
			RHS: []ir.Expr{&ir.MakeChan{Capacity: idn("c")}}}, true},
	} {
		if got := definesShadow(c.a); got != c.want {
			t.Errorf("definesShadow(%v) = %v, want %v", c.a, got, c.want)
		}
	}
}
