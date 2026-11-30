package translate

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"

	"github.com/gada-lang/gada/compiler/internal/ir"
)

// TestRangeXType pins the range expression's type the emitter
// dispatches on: every Go shape, untyped constants at their default
// type, and nil for a type the IR does not model.
func TestRangeXType(t *testing.T) {
	t.Parallel()
	f := typedFile(t, `package p
type Str string
type Num int
func f(s []int, m map[int]int, c chan int, str string, n int, my Str, num Num) {
	for range s {}
	for range m {}
	for range c {}
	for range str {}
	for range "lit" {}
	for range n {}
	for range 10 {}
	for range my {}
	for range num {}
}`)
	body := funcBody(t, f)
	want := []string{"SliceType", "MapType", "ChanType", "StringType",
		"StringType", "IntType", "IntType", "StringType", "IntType"}
	if len(body) != len(want) {
		t.Fatalf("got %d stmts, want %d", len(body), len(want))
	}
	for i, s := range body {
		r, ok := s.(*ir.RangeStmt)
		if !ok {
			t.Fatalf("stmt %d: want RangeStmt, got %T", i, s)
		}
		got := ""
		if r.XType != nil {
			got = r.XType.NodeKind()
		}
		if got != want[i] {
			t.Errorf("stmt %d: XType %q, want %q", i, got, want[i])
		}
	}
}

// TestRangeXTypeWithoutInfo: no *types.Info leaves XType nil (the
// emitter then falls back to an identifier's tracked type).
func TestRangeXTypeWithoutInfo(t *testing.T) {
	t.Parallel()
	af, err := parser.ParseFile(token.NewFileSet(), "x.go", `package p
func f(m map[int]int) { for k := range m { _ = k } }`, 0)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := File(af, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := pkg.Files[0].Decls[0].(*ir.Function).Body[0].(*ir.RangeStmt)
	if r.XType != nil {
		t.Fatalf("XType = %#v, want nil", r.XType)
	}
	tr := &translator{}
	if got := tr.rangeXType(&ast.Ident{Name: "m"}); got != nil {
		t.Fatalf("rangeXType without info = %#v", got)
	}
	// With info: an expression info does not type, and a type the IR
	// does not model ([3]bool), are both nil.
	a := &ast.Ident{Name: "a"}
	tr = &translator{info: &types.Info{Types: map[ast.Expr]types.TypeAndValue{
		a: {Type: types.NewArray(types.Typ[types.Bool], 3)},
	}}}
	if got := tr.rangeXType(&ast.Ident{Name: "untyped"}); got != nil {
		t.Fatalf("rangeXType of an untyped expr = %#v", got)
	}
	if got := tr.rangeXType(a); got != nil {
		t.Fatalf("rangeXType of [3]bool = %#v", got)
	}
}

// TestBranchStmts: bare break/continue lower to ir.Branch; labelled
// forms, goto and fallthrough are rejected with the item that owns
// them.
func TestBranchStmts(t *testing.T) {
	t.Parallel()
	f := typedFile(t, `package p
func f(s []int) {
	for range s {
		break
		continue
	}
}`)
	r := funcBody(t, f)[0].(*ir.RangeStmt)
	if len(r.Body) != 2 {
		t.Fatalf("body = %#v", r.Body)
	}
	for i, tok := range []string{"break", "continue"} {
		b, ok := r.Body[i].(*ir.Branch)
		if !ok || b.Tok != tok || b.Label != "" {
			t.Fatalf("stmt %d = %#v, want bare %s", i, r.Body[i], tok)
		}
	}
	for _, src := range []string{
		"package p\nfunc f() { for { goto L }; L: }",
		"package p\nfunc f() { L: for { break L } }",
		"package p\nfunc f() { L: for { continue L } }",
	} {
		af, err := parser.ParseFile(token.NewFileSet(), "x.go", src, 0)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = File(af, nil); err == nil {
			t.Errorf("%q: err = %v", src, err)
		}
	}
	tr := &translator{}
	for _, s := range []*ast.BranchStmt{
		{Tok: token.GOTO, Label: ast.NewIdent("L")},
		{Tok: token.FALLTHROUGH},
		{Tok: token.BREAK, Label: ast.NewIdent("L")},
	} {
		if _, err := tr.transBranch(s); err == nil ||
			!strings.Contains(err.Error(), "control-flow item") {
			t.Errorf("%s: err = %v", s.Tok, err)
		}
	}
}
