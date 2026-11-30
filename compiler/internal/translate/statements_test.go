package translate

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"testing"

	"github.com/gada-lang/gada/compiler/internal/ir"
)

// typedFile parses and type-checks src (one file, package p) and
// translates it with *types.Info, the way the gada driver does.
func typedFile(t *testing.T, src string) *ir.File {
	t.Helper()
	fset := token.NewFileSet()
	af, err := parser.ParseFile(fset, "x.go", src, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs:  map[*ast.Ident]types.Object{},
		Uses:  map[*ast.Ident]types.Object{},
	}
	conf := types.Config{Importer: importer.Default()}
	if _, err := conf.Check("p", fset, []*ast.File{af}, info); err != nil {
		t.Fatalf("typecheck: %v", err)
	}
	pkg, err := File(af, info)
	if err != nil {
		t.Fatalf("translate: %v", err)
	}
	return pkg.Files[0]
}

// funcBody returns the body of the top-level function f.
func funcBody(t *testing.T, file *ir.File) []ir.Stmt {
	t.Helper()
	for _, d := range file.Decls {
		if fn, ok := d.(*ir.Function); ok && fn.Name == "f" {
			return fn.Body
		}
	}
	t.Fatal("no function f")
	return nil
}

// selfOp asserts s is `lhs = lhs op rhs` and returns the BinOp.
func selfOp(t *testing.T, s ir.Stmt, op string) *ir.BinOp {
	t.Helper()
	a, ok := s.(*ir.Assign)
	if !ok || a.Define || len(a.LHS) != 1 || len(a.RHS) != 1 {
		t.Fatalf("want a plain 1:1 Assign, got %#v", s)
	}
	b, ok := a.RHS[0].(*ir.BinOp)
	if !ok || b.Op != op {
		t.Fatalf("want RHS BinOp %q, got %#v", op, a.RHS[0])
	}
	if a.LHS[0] == b.X {
		t.Fatalf("LHS and RHS operand must be distinct IR nodes")
	}
	if a.LHS[0].NodeKind() != b.X.NodeKind() {
		t.Fatalf("operand kind %s differs from LHS kind %s", b.X.NodeKind(), a.LHS[0].NodeKind())
	}
	return b
}

func TestIncDecLowersToSelfAssign(t *testing.T) {
	t.Parallel()
	f := typedFile(t, `package p
type P struct{ X int }
func f(p P, a []int, m map[int]int, i int) {
	i++
	i--
	p.X++
	a[i]++
	m[1]--
	fl := 1.5
	fl++
}`)
	body := funcBody(t, f)
	for i, op := range []string{"+", "-", "+", "+", "-"} {
		b := selfOp(t, body[i], op)
		lit, ok := b.Y.(*ir.Lit)
		if !ok || lit.Kind != ir.LitInt || lit.Value != "1" {
			t.Errorf("stmt %d: want int literal 1, got %#v", i, b.Y)
		}
		if _, ok := b.Type.(*ir.IntType); !ok {
			t.Errorf("stmt %d: BinOp.Type = %#v, want IntType", i, b.Type)
		}
	}
	if _, ok := body[2].(*ir.Assign).LHS[0].(*ir.Selector); !ok {
		t.Errorf("p.X++ LHS is not a Selector")
	}
	if _, ok := body[3].(*ir.Assign).LHS[0].(*ir.IndexExpr); !ok {
		t.Errorf("a[i]++ LHS is not an IndexExpr")
	}
	b := selfOp(t, body[6], "+")
	if lit := b.Y.(*ir.Lit); lit.Kind != ir.LitFloat || lit.Value != "1.0" {
		t.Errorf("float ++ must add 1.0, got %#v", lit)
	}
}

func TestIncDecWithoutInfo(t *testing.T) {
	t.Parallel()
	fset := token.NewFileSet()
	af, err := parser.ParseFile(fset, "x.go", `package p
func f() { x := 1.5; x++ }`, 0)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := File(af, nil)
	if err != nil {
		t.Fatal(err)
	}
	b := selfOp(t, pkg.Files[0].Decls[0].(*ir.Function).Body[1], "+")
	// Without *types.Info the operand's type is unknown: the literal
	// stays integral and the BinOp carries no type.
	if lit := b.Y.(*ir.Lit); lit.Kind != ir.LitInt {
		t.Errorf("want int literal without info, got %#v", lit)
	}
	if b.Type != nil {
		t.Errorf("BinOp.Type = %#v, want nil without info", b.Type)
	}
}

func TestCompoundAssignAllElevenOps(t *testing.T) {
	t.Parallel()
	f := typedFile(t, `package p
func f(x, y int) {
	x += y
	x -= y
	x *= y
	x /= y
	x %= y
	x &= y
	x |= y
	x ^= y
	x <<= y
	x >>= y
	x &^= y
}`)
	body := funcBody(t, f)
	ops := []string{"+", "-", "*", "/", "%", "&", "|", "^", "<<", ">>", "&^"}
	if len(body) != len(ops) {
		t.Fatalf("want %d stmts, got %d", len(ops), len(body))
	}
	for i, op := range ops {
		b := selfOp(t, body[i], op)
		if id, ok := b.Y.(*ir.Ident); !ok || id.Name != "y" {
			t.Errorf("%s=: RHS operand = %#v, want y", op, b.Y)
		}
	}
}

func TestCompoundAssignStringConcatTyped(t *testing.T) {
	t.Parallel()
	f := typedFile(t, `package p
func f(s string) { s += "x" }`)
	b := selfOp(t, funcBody(t, f)[0], "+")
	if _, ok := b.Type.(*ir.StringType); !ok {
		t.Errorf("string += BinOp.Type = %#v, want StringType", b.Type)
	}
}

func TestDefineCarriesDeclaredTypes(t *testing.T) {
	t.Parallel()
	f := typedFile(t, `package p
func g() (int, error) { return 0, nil }
func f(a, b string, m map[int]bool) {
	s := a + b
	n, err := g()
	_, e2 := g()
	mm := m
	_ = s
	_, _, _, _ = n, err, e2, mm
	var k int
	n, k2 := g()
	_, _ = k, k2
}`)
	body := funcBody(t, f)
	a0 := body[0].(*ir.Assign)
	if _, ok := a0.Types[0].(*ir.StringType); !ok {
		t.Errorf("s := a + b: Types = %#v", a0.Types)
	}
	if b, ok := a0.RHS[0].(*ir.BinOp); !ok || b.Type == nil {
		t.Errorf("a + b BinOp carries no type: %#v", a0.RHS[0])
	}
	a1 := body[1].(*ir.Assign)
	if _, ok := a1.Types[0].(*ir.IntType); !ok {
		t.Errorf("n: %#v", a1.Types)
	}
	if _, ok := a1.Types[1].(*ir.ErrorType); !ok {
		t.Errorf("err: %#v", a1.Types)
	}
	a2 := body[2].(*ir.Assign)
	if a2.Types[0] != nil {
		t.Errorf("`_` must have a nil type, got %#v", a2.Types[0])
	}
	a3 := body[3].(*ir.Assign)
	if mt, ok := a3.Types[0].(*ir.MapType); !ok || mt.Key.NodeKind() != "IntType" || mt.Value.NodeKind() != "BoolType" {
		t.Errorf("mm: %#v", a3.Types)
	}
	// `n, k2 := g()` re-assigns n: only k2 is declared.
	a := body[7].(*ir.Assign)
	if a.Types[0] != nil || a.Types[1] == nil {
		t.Errorf("redeclaring define: Types = %#v", a.Types)
	}
}

func TestDefineOfOnlyBlankHasNoTypes(t *testing.T) {
	t.Parallel()
	tr := &translator{info: &types.Info{Defs: map[*ast.Ident]types.Object{}}}
	if got := tr.defineTypes([]ast.Expr{ast.NewIdent("_")}); got != nil {
		t.Errorf("defineTypes(_) = %#v, want nil", got)
	}
	if got := (&translator{}).defineTypes([]ast.Expr{ast.NewIdent("x")}); got != nil {
		t.Errorf("defineTypes without info = %#v, want nil", got)
	}
	if got := tr.defineTypes([]ast.Expr{&ast.BasicLit{Kind: token.INT, Value: "1"}}); got != nil {
		t.Errorf("defineTypes(non-ident) = %#v, want nil", got)
	}
}

func TestTypeOfAndIsFloatEdgeCases(t *testing.T) {
	t.Parallel()
	x := ast.NewIdent("x")
	if (&translator{}).typeOf(x) != nil || (&translator{}).isFloat(x) {
		t.Error("no info: typeOf must be nil and isFloat false")
	}
	tr := &translator{info: &types.Info{Types: map[ast.Expr]types.TypeAndValue{}}}
	if tr.typeOf(x) != nil || tr.isFloat(x) {
		t.Error("untyped expr: typeOf must be nil and isFloat false")
	}
}

func TestBlankAssignCarriesValueType(t *testing.T) {
	t.Parallel()
	f := typedFile(t, `package p
func g() int { return 1 }
func f() { _ = g() }`)
	a := funcBody(t, f)[0].(*ir.Assign)
	if len(a.Types) != 1 {
		t.Fatalf("_ = g(): Types = %#v", a.Types)
	}
	if _, ok := a.Types[0].(*ir.IntType); !ok {
		t.Errorf("_ = g(): Types = %#v, want IntType", a.Types)
	}
}

func TestIfInitTranslated(t *testing.T) {
	t.Parallel()
	f := typedFile(t, `package p
func g() int { return 1 }
func f() {
	if v := g(); v > 0 {
	} else if w := v + 1; w > 2 {
	}
}`)
	s := funcBody(t, f)[0].(*ir.If)
	if a, ok := s.Init.(*ir.Assign); !ok || !a.Define {
		t.Fatalf("if Init = %#v, want a define", s.Init)
	}
	nested := s.Else[0].(*ir.If)
	if nested.Init == nil {
		t.Fatal("else-if lost its init statement")
	}
}
