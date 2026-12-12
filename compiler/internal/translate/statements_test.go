package translate

import (
	"go/ast"
	"go/constant"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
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

func TestConstUsesInlined(t *testing.T) {
	t.Parallel()
	f := typedFile(t, `package p
const (
	A = iota
	B
)
const S = "hi"
const F = 2.5
const N = 3
const T = true
const Big = 1e100
func f() {
	const local = 4
	var fl float64 = N
	_ = B
	_ = S
	_ = F
	_ = T
	_ = local
	_ = Big * fl
}`)
	body := funcBody(t, f)
	if len(body) != 7 {
		t.Fatalf("local const must lower to no statement; got %d stmts", len(body))
	}
	want := []struct {
		kind  ir.LitKind
		value string
	}{
		{ir.LitFloat, "3.0"},
		{ir.LitInt, "1"},
		{ir.LitString, `"hi"`},
		{ir.LitFloat, "2.5"},
		{ir.LitBool, "true"},
		{ir.LitInt, "4"},
	}
	for i, w := range want {
		a := body[i].(*ir.Assign)
		lit, ok := a.RHS[0].(*ir.Lit)
		if !ok || lit.Kind != w.kind || lit.Value != w.value {
			t.Errorf("stmt %d: got %#v, want %s %s", i, a.RHS[0], w.kind, w.value)
		}
	}
	big := body[6].(*ir.Assign).RHS[0].(*ir.BinOp).X.(*ir.Lit)
	if big.Value != "1.0e+100" {
		t.Errorf("1e100 spelled %q, want 1.0e+100", big.Value)
	}
	for _, d := range f.Decls {
		if _, ok := d.(*ir.Function); !ok {
			t.Errorf("const decls must not produce IR decls, got %T", d)
		}
	}
}

func TestConstValueLitEdgeCases(t *testing.T) {
	t.Parallel()
	if lit := constValueLit(constant.MakeImag(constant.MakeInt64(1)), types.Typ[types.Complex128]); lit != nil {
		t.Errorf("complex const: got %#v, want nil", lit)
	}
	for in, want := range map[float64]string{1.5: "1.5", 3: "3.0", 1e100: "1.0e+100", 1.5e-9: "1.5e-09"} {
		if got := adaFloat(in); got != want {
			t.Errorf("adaFloat(%v) = %q, want %q", in, got, want)
		}
	}
	// A const identifier without a recorded type/value is left alone.
	id := ast.NewIdent("c")
	tr := &translator{info: &types.Info{
		Uses:  map[*ast.Ident]types.Object{id: types.NewConst(token.NoPos, types.NewPackage("p", "p"), "c", types.Typ[types.Int], constant.MakeInt64(1))},
		Types: map[ast.Expr]types.TypeAndValue{},
	}}
	if lit := tr.constLit(id); lit != nil {
		t.Errorf("const use without Types entry: got %#v, want nil", lit)
	}
}

// TestSizedConstKind pins which folded constants carry their kind: the
// sized and unsigned integer kinds do; int, byte, untyped constants and
// defined types do not (their literal takes Go int's or the context's
// type).
func TestSizedConstKind(t *testing.T) {
	t.Parallel()
	if k, ok := sizedConstKind(types.Typ[types.Uint64]).(*ir.IntType); !ok || k.Kind != "uint64" {
		t.Errorf("uint64: got %#v", k)
	}
	if k, ok := sizedConstKind(types.Universe.Lookup("rune").Type()).(*ir.IntType); !ok || k.Kind != "int32" {
		t.Errorf("rune: got %#v", k)
	}
	named := types.NewNamed(types.NewTypeName(token.NoPos, nil, "D", nil), types.Typ[types.Int64], nil)
	for _, typ := range []types.Type{types.Typ[types.Int], types.Typ[types.Uint8],
		types.Typ[types.UntypedInt], types.Typ[types.Float64], named} {
		if k := sizedConstKind(typ); k != nil {
			t.Errorf("%v: got %#v, want nil", typ, k)
		}
	}
	lit := constValueLit(constant.MakeUint64(1<<64-1), types.Typ[types.Uint64])
	if k, ok := lit.Type.(*ir.IntType); !ok || k.Kind != "uint64" || lit.Value != "18446744073709551615" {
		t.Errorf("uint64 max: got %#v", lit)
	}
}

func TestPkgVarsTranslated(t *testing.T) {
	t.Parallel()
	f := typedFile(t, `package p
var a int
var b, c = 1, "x"
var (
	d = []int{1}
)
func f() {}`)
	var vds []*ir.VarDecl
	for _, d := range f.Decls {
		if vd, ok := d.(*ir.VarDecl); ok {
			vds = append(vds, vd)
		}
	}
	if len(vds) != 4 {
		t.Fatalf("want 4 VarDecls, got %d", len(vds))
	}
	if vds[0].Name != "a" || vds[0].Value != nil || vds[0].Type.NodeKind() != "IntType" {
		t.Errorf("a: %#v", vds[0])
	}
	if vds[2].Name != "c" || vds[2].Type.NodeKind() != "StringType" || vds[2].Value == nil {
		t.Errorf("c: %#v", vds[2])
	}
	if vds[3].Type.NodeKind() != "SliceType" {
		t.Errorf("d: %#v", vds[3])
	}
}

func TestPkgVarsRejected(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, src, want string }{
		{"multi-value", `package p
func g() (int, int) { return 1, 2 }
var a, b = g()`, "multi-value"},
		{"unsupported type", `package p
var z complex128`, "unsupported type"},
		{"bad initialiser", `package p
var z = func() int { return 1 }()`, "outside a function body escapes"},
	} {
		c := c
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			fset := token.NewFileSet()
			af, err := parser.ParseFile(fset, "x.go", c.src, 0)
			if err != nil {
				t.Fatal(err)
			}
			info := &types.Info{
				Types: map[ast.Expr]types.TypeAndValue{},
				Defs:  map[*ast.Ident]types.Object{},
				Uses:  map[*ast.Ident]types.Object{},
			}
			if _, err := (&types.Config{}).Check("p", fset, []*ast.File{af}, info); err != nil {
				t.Fatal(err)
			}
			_, err = File(af, info)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want error containing %q", err, c.want)
			}
		})
	}
	// A name the type checker never saw.
	tr := &translator{info: &types.Info{Defs: map[*ast.Ident]types.Object{}}}
	gd := &ast.GenDecl{Tok: token.VAR, Specs: []ast.Spec{&ast.ValueSpec{Names: []*ast.Ident{ast.NewIdent("q")}}}}
	if _, err := tr.transPkgVars(gd); err == nil || !strings.Contains(err.Error(), "no type information") {
		t.Fatalf("got %v", err)
	}
}

func TestDefineMarksRedeclaredNames(t *testing.T) {
	t.Parallel()
	f := typedFile(t, `package p
func g() (int, error) { return 0, nil }
func f() (err error) {
	n, err := g()
	m, k := 1, 2
	_, _ = n, m+k
	return
}`)
	body := funcBody(t, f)
	a := body[0].(*ir.Assign)
	if len(a.Redeclared) != 2 || a.Redeclared[0] || !a.Redeclared[1] {
		t.Errorf("n, err := g(): Redeclared = %v, want [false true]", a.Redeclared)
	}
	if b := body[1].(*ir.Assign); b.Redeclared != nil {
		t.Errorf("m, k := 1, 2: Redeclared = %v, want nil", b.Redeclared)
	}
	if got := (&translator{}).redeclared([]ast.Expr{ast.NewIdent("x")}); got != nil {
		t.Errorf("redeclared without info = %v, want nil", got)
	}
}

func TestParallelAssignCarriesOperandTypes(t *testing.T) {
	t.Parallel()
	f := typedFile(t, `package p
func f(s string) {
	x, y := 1, 2
	x, s = y, "a"
	_, _ = x, s
}`)
	a := funcBody(t, f)[1].(*ir.Assign)
	if len(a.Types) != 2 {
		t.Fatalf("x, s = y, \"a\": Types = %#v", a.Types)
	}
	if _, ok := a.Types[0].(*ir.IntType); !ok {
		t.Errorf("Types[0] = %#v, want IntType", a.Types[0])
	}
	if _, ok := a.Types[1].(*ir.StringType); !ok {
		t.Errorf("Types[1] = %#v, want StringType", a.Types[1])
	}
}

func TestPkgBlankVarsBecomeSyntheticVars(t *testing.T) {
	t.Parallel()
	f := typedFile(t, `package p
func g() int { return 1 }
var _ = g()
var _ int
var _, keep = g(), 2`)
	var names []string
	for _, d := range f.Decls {
		if vd, ok := d.(*ir.VarDecl); ok {
			names = append(names, vd.Name)
			if vd.Name != "keep" && vd.Value == nil {
				t.Errorf("%s: blank var lost its initialiser", vd.Name)
			}
		}
	}
	want := "gada_Blank_1 gada_Blank_2 keep"
	if got := strings.Join(names, " "); got != want {
		t.Errorf("package vars = %q, want %q (`var _ T` declares nothing)", got, want)
	}
}

// TestFoldConstantExpressions: constant expressions become literals of
// their context type; named/sized constants, non-constant expressions
// and float literals keep their ordinary path (review finding 6, 7).
func TestFoldConstantExpressions(t *testing.T) {
	t.Parallel()
	body := funcBody(t, typedFile(t, `package p
import "time"
const Big = 1 << 40
func f(x int, g float64) {
	a := Big >> 38
	b := float64(2)
	c := "x" + "y"
	d := !true
	e := time.Second * 2
	h := x + 1
	g += 2
	var k byte = 1 + 2
	l := 2.5
	_, _, _, _, _, _, _, _ = a, b, c, d, e, h, k, l
}`))
	rhs := func(i int) ir.Expr { return body[i].(*ir.Assign).RHS[0] }
	lit := func(i int) *ir.Lit {
		l, ok := rhs(i).(*ir.Lit)
		if !ok {
			t.Fatalf("stmt %d: want a folded literal, got %#v", i, rhs(i))
		}
		return l
	}
	for i, want := range []ir.Lit{
		{Kind: ir.LitInt, Value: "4"},
		{Kind: ir.LitFloat, Value: "2.0"},
		{Kind: ir.LitString, Value: `"xy"`},
		{Kind: ir.LitBool, Value: "false"},
	} {
		if got := lit(i); *got != want {
			t.Errorf("stmt %d: got %#v, want %#v", i, *got, want)
		}
	}
	if _, ok := rhs(4).(*ir.Lit); ok {
		t.Error("a time.Duration constant must keep its own lowering")
	}
	if _, ok := rhs(5).(*ir.BinOp); !ok {
		t.Error("x + 1 is not constant")
	}
	if two := selfOp(t, body[6], "+").Y.(*ir.Lit); two.Kind != ir.LitFloat || two.Value != "2.0" {
		t.Errorf("g += 2: got %#v", two)
	}
	if _, ok := rhs(7).(*ir.Lit); ok {
		t.Error("a byte constant expression must keep its own lowering")
	}
	if l := lit(8); l.Value != "2.5" {
		t.Errorf("a float literal keeps its spelling, got %q", l.Value)
	}
}

// TestDeferRecordsArgTypes: the emitter evaluates a deferred call's
// arguments at the defer statement, so their types travel in the IR.
func TestDeferRecordsArgTypes(t *testing.T) {
	t.Parallel()
	body := funcBody(t, typedFile(t, `package p
func g(a int, s string) {}
func f(x int) {
	defer g(x, "s")
	defer close(make(chan int))
}`))
	d := body[0].(*ir.DeferStmt)
	if len(d.ArgTypes) != 2 {
		t.Fatalf("got %#v", d.ArgTypes)
	}
	if _, ok := d.ArgTypes[0].(*ir.IntType); !ok {
		t.Errorf("arg 1: %#v", d.ArgTypes[0])
	}
	if _, ok := d.ArgTypes[1].(*ir.StringType); !ok {
		t.Errorf("arg 2: %#v", d.ArgTypes[1])
	}
	if b := body[1].(*ir.DeferStmt); len(b.ArgTypes) != 1 {
		t.Errorf("builtin defer: %#v", b.ArgTypes)
	}
}

// TestByteContextAndShiftCountType pins the two pieces of type context
// the emitter needs for bytes and shifts: an integer constant go/types
// types as a byte is wrapped in a byte conversion (a byte is an Ada
// Character), and a shift records its count's Go type, also through a
// compound `<<=`.
func TestByteContextAndShiftCountType(t *testing.T) {
	t.Parallel()
	f := typedFile(t, `package p
const k byte = 7
func f(x int, c byte) {
	var b byte = 250
	b = k
	_ = x << c
	x >>= c
	_ = b
}`)
	body := f.Decls[0].(*ir.Function).Body
	for i := 0; i < 2; i++ {
		cv, ok := body[i].(*ir.Assign).RHS[0].(*ir.Convert)
		if !ok {
			t.Fatalf("stmt %d: RHS %T, want *ir.Convert", i, body[i].(*ir.Assign).RHS[0])
		}
		if _, toByte := cv.To.(*ir.ByteType); !toByte {
			t.Errorf("stmt %d: converts to %T", i, cv.To)
		}
	}
	shl := body[2].(*ir.Assign).RHS[0].(*ir.BinOp)
	if _, ok := shl.CountType.(*ir.ByteType); !ok {
		t.Errorf("x << c: CountType %#v, want byte", shl.CountType)
	}
	shr := body[3].(*ir.Assign).RHS[0].(*ir.BinOp)
	if _, ok := shr.CountType.(*ir.ByteType); !ok || shr.Op != ">>" {
		t.Errorf("x >>= c: %#v, want a >> with a byte count type", shr)
	}
}
