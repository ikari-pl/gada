package emit

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"

	"github.com/gada-lang/gada/compiler/internal/ir"
	"github.com/gada-lang/gada/compiler/internal/translate"
)

// goToAda runs the real front end (parse + type-check + translate with
// *types.Info) over a `package main` source and returns main.adb, or
// the emit error.
func goToAda(t *testing.T, src string) (string, error) {
	t.Helper()
	fset := token.NewFileSet()
	af, err := parser.ParseFile(fset, "main.go", src, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs:  map[*ast.Ident]types.Object{},
		Uses:  map[*ast.Ident]types.Object{},
	}
	conf := types.Config{Importer: importer.Default()}
	if _, err := conf.Check("main", fset, []*ast.File{af}, info); err != nil {
		t.Fatalf("typecheck: %v", err)
	}
	pkg, err := translate.File(af, info)
	if err != nil {
		t.Fatalf("translate: %v", err)
	}
	pkg.Files[0].Name = "main.go"
	files, err := PackageFiles(pkg)
	if err != nil {
		return "", err
	}
	checkHiddenNames(t, "main.adb", files["main.adb"])
	return files["main.adb"], nil
}

func mustGoToAda(t *testing.T, src string) string {
	t.Helper()
	out, err := goToAda(t, src)
	if err != nil {
		t.Fatalf("emit: %v", err)
	}
	return out
}

// wantInOrder asserts each fragment occurs in out, in the given order.
// Whitespace runs compare equal (the emitter wraps long lines).
func wantInOrder(t *testing.T, out string, frags ...string) {
	t.Helper()
	flat := strings.Join(strings.Fields(out), " ")
	pos := 0
	for _, f := range frags {
		f = strings.Join(strings.Fields(f), " ")
		i := strings.Index(flat[pos:], f)
		if i < 0 {
			t.Fatalf("missing (in order) %q in:\n%s", f, out)
		}
		pos += i + len(f)
	}
}

func TestEmitIncDecAndCompoundAssign(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
type Q struct{ X int }
func main() {
	n := 0
	p := Q{X: 1}
	a := []int{1, 2}
	n++
	n--
	p.X += 2
	a[1] *= 3
	n %= 4
	n /= 2
	n -= 1
}`)
	wantInOrder(t, out,
		"N := N + 1;",
		"N := N - 1;",
		"P.X := P.X + 2;",
		"Slices_Of_Int.Set_Element (A, 1 + 1, Slices_Of_Int.Element (A, 1 + 1) * 3);",
		"N := N rem 4;",
		"N := N / 2;",
		"N := N - 1;")
	if strings.Contains(out, "Gada.Core.Ints.Sh") {
		t.Errorf("no shift: Shl/Shr must not be called:\n%s", out)
	}
}

// Go's bitwise operators on int are Ada operator syntax that resolves
// to Gada.Core.Ints' bit-level overrides; shifts call Shl/Shr
// (ADR-0012 decision 4).
func TestEmitBitwiseOpsUseIntsOperators(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
func main() {
	b := 1
	b &= 3
	b |= 4
	b ^= 5
	b &^= 6
	b <<= 7
	b >>= 8
	b = ^b
}`)
	wantInOrder(t, out,
		"with Gada.Core.Ints; use Gada.Core.Ints;",
		"B := B and 3;",
		"B := B or 4;",
		"B := B xor 5;",
		"B := B and not Gada.Core.Ints.Int'(6);",
		"B := Gada.Core.Ints.Shl (B, 7);",
		"B := Gada.Core.Ints.Shr (B, 8);",
		"B := not B;")
}

func TestEmitStringConcatIsAmpersand(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
func main() {
	s := "a"
	s += "b"
	u := s + "c"
	_ = u
}`)
	wantInOrder(t, out,
		`S := Ada.Strings.Unbounded.To_Unbounded_String (Ada.Strings.Unbounded.To_String (S) & "b");`,
		"U : Ada.Strings.Unbounded.Unbounded_String :=")
}

func TestEmitIntegerLiteralBases(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
func main() {
	x := 0xFF
	x = 0o17
	x = 0b101
	x = 1_000
	x = 017
	_ = x
}`)
	wantInOrder(t, out, "X : Gada.Core.Ints.Int := 255;", "X := 15;", "X := 5;", "X := 1000;", "X := 15;")
	e := newEmitter("main", &ir.File{})
	if got := e.emitLit(&ir.Lit{Kind: ir.LitInt, Value: "0xZZ"}); got != "0xZZ" || e.err == nil {
		t.Errorf("bad int literal: got %q, err %v", got, e.err)
	}
}

func TestEmitDefineAnywhereOpensDeclareBlock(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func main() {
	fmt.Println("a")
	x := 1
	fmt.Println(x)
	if x > 0 {
		y := x + 1
		fmt.Println(y)
	}
	for i := 0; i < 2; i++ {
		z := i * 2
		_ = z
	}
}`)
	wantInOrder(t, out,
		"begin",
		`Print ("a");`,
		"declare",
		"X : Gada.Core.Ints.Int := 1;",
		"begin",
		"Print (X);",
		"if X > 0 then",
		"declare",
		"Y : Gada.Core.Ints.Int := X + 1;",
		"begin",
		"Print (Y);",
		"end;",
		"end if;",
		"for I in Gada.Core.Ints.Int range 0 .. 2 - 1 loop",
		"declare",
		"Z : Gada.Core.Ints.Int := I * 2;",
		"begin",
		"null;",
		"end;",
		"end loop;",
		"end;",
		"end Main;")
}

func TestEmitDefineOnlyBlockGetsNull(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func main() {
	fmt.Println("a")
	var v int
	_ = v
}`)
	wantInOrder(t, out, "declare", "V : Gada.Core.Ints.Int := 0;", "begin", "null;", "end;")
}

func TestEmitIfInit(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func half(n int) int { return n / 2 }
func main() {
	x := 3
	if h := half(x); h > 0 {
		fmt.Println(h)
	} else if q := h + 10; q > 5 {
		fmt.Println(q)
	} else if h < -5 {
		fmt.Println(x)
	}
	if x = 4; x > 1 {
		fmt.Println(x)
	}
}`)
	wantInOrder(t, out,
		"declare",
		"H : Gada.Core.Ints.Int := Half (X);",
		"begin",
		"if H > 0 then",
		"Print (H);",
		"else",
		"declare",
		"Q : Gada.Core.Ints.Int := H + 10;",
		"begin",
		"if Q > 5 then",
		"elsif H < (-5) then",
		"end if;",
		"end;",
		"end if;",
		"end;",
		"X := 4;",
		"if X > 1 then")
}

func TestEmitEmptyIfBranchesGetNull(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
func main() {
	x := 1
	if x > 0 {
	} else if x < 0 {
	} else {
	}
}`)
	// An empty Go `else {}` has no statements: no Ada else part.
	wantInOrder(t, out, "if X > 0 then", "null;", "elsif X < 0 then", "null;", "end if;")
}

func TestEmitNestedDefineDrainsOutCall(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import (
	"fmt"
	"strconv"
)
func main() {
	fmt.Println("go")
	if true {
		n, err := strconv.Atoi("42")
		fmt.Println(n)
		_ = err
	}
}`)
	wantInOrder(t, out,
		"if True then",
		"declare",
		"N : Gada.Core.Ints.Int",
		"Err : Gada.Std.Errors.Error_Access",
		"begin",
		`Gada.Std.Strconv.Atoi ("42", N, Err);`,
		"Print (N);",
		"end;",
		"end if;")
}

func TestEmitBlankAssign(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
func f() int { return 3 }
func main() {
	x := 1
	_ = f()
	_ = x
	_ = x + f()
}`)
	wantInOrder(t, out,
		"declare",
		"Gada_Discard_1 : constant Gada.Core.Ints.Int := F;",
		"pragma Unreferenced (Gada_Discard_1);",
		"begin",
		"null;",
		"end;",
		"null;",
		"Gada_Discard_2 : constant Gada.Core.Ints.Int := X + F;")
}

func TestEmitBlankAssignUnknownType(t *testing.T) {
	t.Parallel()
	// Hand-built IR without *types.Info: the value's type is unknown.
	_, err := emitMainErr(&ir.Assign{
		LHS: []ir.Expr{&ir.Ident{Name: "_"}},
		RHS: []ir.Expr{&ir.BinOp{Op: "+", X: &ir.Ident{Name: "a"}, Y: &ir.Ident{Name: "b"}}},
	})
	if err == nil || !strings.Contains(err.Error(), "type of expr is unknown") {
		t.Fatalf("want unknown-type error, got %v", err)
	}
	_, err = emitMainErr(&ir.Assign{
		LHS:   []ir.Expr{&ir.Ident{Name: "_"}},
		RHS:   []ir.Expr{&ir.BinOp{Op: "+", X: &ir.Ident{Name: "a"}, Y: &ir.Ident{Name: "b"}}},
		Types: []ir.Type{&ir.NamedType{Name: "Nope"}},
	})
	if err == nil || !strings.Contains(err.Error(), "Nope") {
		t.Fatalf("want typeName error, got %v", err)
	}
}

func TestEmitDefineFallsBackOnDeclaredType(t *testing.T) {
	t.Parallel()
	// Without a declared type, a define whose RHS shape is untypeable
	// still fails loudly.
	_, err := emitMainErr(&ir.Assign{
		Define: true,
		LHS:    []ir.Expr{&ir.Ident{Name: "x"}},
		RHS:    []ir.Expr{&ir.BinOp{Op: "+", X: &ir.Lit{Kind: ir.LitInt, Value: "1"}, Y: &ir.Lit{Kind: ir.LitInt, Value: "2"}}},
	})
	if err == nil {
		t.Fatal("want an error for an untyped binop define")
	}
	// A declared type the emitter cannot render surfaces its error.
	_, err = emitMainErr(&ir.Assign{
		Define: true,
		LHS:    []ir.Expr{&ir.Ident{Name: "x"}},
		RHS:    []ir.Expr{&ir.BinOp{Op: "+", X: &ir.Lit{Kind: ir.LitInt, Value: "1"}, Y: &ir.Lit{Kind: ir.LitInt, Value: "2"}}},
		Types:  []ir.Type{&ir.NamedType{Name: "Nope"}},
	})
	if err == nil || !strings.Contains(err.Error(), "Nope") {
		t.Fatalf("want typeName error, got %v", err)
	}
	out, err := emitMainErr(&ir.Assign{
		Define: true,
		LHS:    []ir.Expr{&ir.Ident{Name: "x"}},
		RHS:    []ir.Expr{&ir.BinOp{Op: "+", X: &ir.Lit{Kind: ir.LitInt, Value: "1"}, Y: &ir.Lit{Kind: ir.LitInt, Value: "2"}}},
		Types:  []ir.Type{&ir.IntType{}},
	})
	if err != nil || !strings.Contains(out, "X : Gada.Core.Ints.Int := 1 + 2;") {
		t.Fatalf("declared-type define: err %v\n%s", err, out)
	}
}

// emitMainErr emits `func main() { stmts }` from hand-built IR.
func emitMainErr(stmts ...ir.Stmt) (string, error) {
	pkg := &ir.Package{Name: "main", Files: []*ir.File{{
		Name:  "main.go",
		Decls: []ir.Decl{&ir.Function{Name: "main", Body: stmts}},
	}}}
	files, err := PackageFiles(pkg)
	if err != nil {
		return "", err
	}
	return files["main.adb"], nil
}

func TestPrescanDefinesSeesNestedStrings(t *testing.T) {
	t.Parallel()
	// The only string local is nested in a select / type switch / range
	// body: the with-clause pre-pass must still see it.
	for _, src := range []string{
		`package main
func main() {
	m := map[int]int{1: 1}
	for k := range m {
		s := "x"
		_ = s
		_ = k
	}
}`,
		`package main
type I interface{ M() }
type T struct{}
func (T) M() {}
func pick(x I) {
	switch x.(type) {
	case T:
		s := "x"
		_ = s
	}
}
func main() { pick(T{}) }`,
		`package main
func main() {
	c := make(chan int, 1)
	c <- 1
	select {
	case <-c:
		s := "x"
		_ = s
	}
}`,
		`package main
func main() {
	x := 1
	if s := "x"; x > 0 {
		_ = s
	} else {
		t := "y"
		_ = t
	}
	for i := 0; i < 1; i++ {
		u := "z"
		_ = u
	}
}`,
	} {
		out := mustGoToAda(t, src)
		if !strings.Contains(out, "with Ada.Strings.Unbounded;") {
			t.Errorf("nested string define: missing Unbounded with-clause:\n%s", out)
		}
	}
}

func TestEmitPackageVarsInMain(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
const Limit = 3
var counter int
var name = "gada"
var label string
var squares = []int{1, 4}
var start = seed() + Limit
var after = start + 1
func seed() int { return 40 }
func bump(name string) {
	counter += Limit
	_ = name
}
func main() {
	bump("x")
	name += "!"
	var local string
	_ = local
	fmt.Println(counter, start, len(squares))
}`)
	wantInOrder(t, out,
		"package Slices_Of_Int is new",
		"Counter : Gada.Core.Ints.Int := 0;",
		`Name : Ada.Strings.Unbounded.Unbounded_String := Ada.Strings.Unbounded.To_Unbounded_String ("gada");`,
		"Label : Ada.Strings.Unbounded.Unbounded_String := Ada.Strings.Unbounded.Null_Unbounded_String;",
		"Squares : Slices_Of_Int.Slice := Slices_Of_Int.From_Array ([1, 4]);",
		"Start : Gada.Core.Ints.Int := 0;",
		"After : Gada.Core.Ints.Int := 0;",
		"function Seed return Gada.Core.Ints.Int is",
		"procedure Bump (Name : String) is",
		"Counter := Counter + 3;",
		"begin",
		"Start := Seed + 3;",
		"After := Start + 1;",
		"Bump (\"x\");",
		`Name := Ada.Strings.Unbounded.To_Unbounded_String (Ada.Strings.Unbounded.To_String (Name) & "!");`,
		"Local : Ada.Strings.Unbounded.Unbounded_String := Ada.Strings.Unbounded.Null_Unbounded_String;")
	// The parameter `name` shadows the package string var: it stays a
	// plain String inside Bump (no To_String wrapper).
	if strings.Contains(out, "Discard") {
		t.Errorf("`_ = name` of a parameter must be null;\n%s", out)
	}
}

func TestEmitPackageVarsInMainTypesSpec(t *testing.T) {
	t.Parallel()
	pkg := mustTranslate(t, `package main
type Shape interface{ Area() int }
type Sq struct{ S int }
func (q Sq) Area() int { return q.S * q.S }
var total int
var first = Sq{S: 2}.Area()
func main() {
	var s Shape = Sq{S: 3}
	total += s.Area()
	_ = first
}`)
	files, err := PackageFiles(pkg)
	if err != nil {
		t.Fatalf("emit: %v", err)
	}
	wantInOrder(t, files["main_types.ads"], "package Main_Types is", "Total : Gada.Core.Ints.Int := 0;", "First : Gada.Core.Ints.Int := 0;", "end Main_Types;")
	wantInOrder(t, files["main.adb"], "begin", "First := ", "Total := Total +")
}

func TestEmitPackageVarsInLibraryPackage(t *testing.T) {
	t.Parallel()
	pkg := mustTranslate(t, `package lib
var hits int
var base = f()
func f() int { return 2 }
func Hit() { hits += base }`)
	files, err := PackageFiles(pkg)
	if err != nil {
		t.Fatalf("emit: %v", err)
	}
	wantInOrder(t, files["main.adb"],
		"package body Lib is",
		"Hits : Gada.Core.Ints.Int := 0;",
		"Base : Gada.Core.Ints.Int := 0;",
		"function F return Gada.Core.Ints.Int is",
		"procedure Hit is",
		"begin",
		"Base := F;",
		"end Lib;")
}

// mustTranslate type-checks and translates src (any package name).
func mustTranslate(t *testing.T, src string) *ir.Package {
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
	if _, err := conf.Check(af.Name.Name, fset, []*ast.File{af}, info); err != nil {
		t.Fatalf("typecheck: %v", err)
	}
	pkg, err := translate.File(af, info)
	if err != nil {
		t.Fatalf("translate: %v", err)
	}
	pkg.Files[0].Name = "x.go"
	return pkg
}

func TestEmitNegativeConstParenthesised(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
const Neg = -4
const NegF = -1.5
func main() {
	ten, two := 10, 2.0
	x := ten - Neg
	f := two * NegF
	_ = x
	_ = f
}`)
	wantInOrder(t, out, "X : Gada.Core.Ints.Int := Ten - (-4);", "F : Long_Float := Two * (-1.5);")
}

func TestExprAnyFindsCalls(t *testing.T) {
	t.Parallel()
	call := &ir.Call{Fun: &ir.Ident{Name: "f"}}
	lit := &ir.Lit{Kind: ir.LitInt, Value: "1"}
	for _, c := range []struct {
		name string
		x    ir.Expr
		want bool
	}{
		{"call", call, true},
		{"lit", lit, false},
		{"binop", &ir.BinOp{Op: "+", X: lit, Y: call}, true},
		{"unary", &ir.UnaryOp{Op: "-", X: call}, true},
		{"selector", &ir.Selector{X: call, Sel: "X"}, true},
		{"index", &ir.IndexExpr{X: &ir.Ident{Name: "a"}, Index: call}, true},
		{"slice lit", &ir.SliceLit{Elem: &ir.IntType{}, Elems: []ir.Expr{lit, call}}, true},
		{"slice lit pure", &ir.SliceLit{Elem: &ir.IntType{}, Elems: []ir.Expr{lit}}, false},
		{"map lit", &ir.MapLit{Entries: []*ir.MapEntry{{Key: lit, Value: call}}}, true},
		{"map lit pure", &ir.MapLit{Entries: []*ir.MapEntry{{Key: lit, Value: lit}}}, false},
		{"struct lit", &ir.StructLit{TypeName: "P", Fields: []*ir.StructLitField{{Name: "X", Value: call}}}, true},
		{"struct lit pure", &ir.StructLit{TypeName: "P", Fields: []*ir.StructLitField{{Name: "X", Value: lit}}}, false},
		{"builtin", &ir.BuiltinCall{Name: "len", Args: []ir.Expr{call}}, true},
		{"builtin pure", &ir.BuiltinCall{Name: "len", Args: []ir.Expr{lit}}, false},
		{"slice expr", &ir.SliceExpr{X: &ir.Ident{Name: "s"}, High: call}, true},
		{"slice expr pure", &ir.SliceExpr{X: &ir.Ident{Name: "s"}}, false},
		{"type assert", &ir.TypeAssert{X: call, Type: &ir.IntType{}}, true},
		{"call args", &ir.UnaryOp{Op: "-", X: &ir.Call{Fun: &ir.Ident{Name: "g"}, Args: []ir.Expr{lit}}}, true},
	} {
		isCall := func(x ir.Expr) bool { _, ok := x.(*ir.Call); return ok }
		if got := exprAny(c.x, isCall); got != c.want {
			t.Errorf("%s: exprAny(isCall) = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestEmitPackageChanVar(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
var done = make(chan int, 1)
func main() {
	done <- 1
	close(done)
}`)
	wantInOrder(t, out, "Done : Channels_Of_Int.Channel", "Channels_Of_Int.Send (Done, 1);", "Channels_Of_Int.Close (Done);")
}

// TestEmitDefinePrefersPinnedStdlibType is the regression test for a
// crypto_suite break: Go types `hmac.New(...)` as hash.Hash, but the
// translator pins the port's concrete Hmac type, which the method-call
// lowering needs. The *types.Info type must only fill in when the RHS
// shape gives none.
func TestEmitDefinePrefersPinnedStdlibType(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import (
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
)
func main() {
	fmt.Println("x")
	mac := hmac.New(sha256.New, []byte("k"))
	mac.Write([]byte("m"))
}`)
	wantInOrder(t, out, "Mac : Gada.Std.Crypto.Hmac.Hmac", "Gada.Std.Crypto.Hmac.Write (Mac,")
}

// TestEmitFoldsConstantExpressions: go/types' exact value of a constant
// expression is emitted, not its operations (review-tranche1, finding
// 6: `Big >> 38` with `Big = 1 << 40` raised at run time).
func TestEmitFoldsConstantExpressions(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
const Big = 1 << 40
func main() {
	n := Big >> 38
	f := 1.5 + 2
	var g float64 = 1 << 3
	s := "a" + "b"
	b := 3 > 2
	k := -(2 + 3)
	l := len("abc") * 2
	_, _, _, _, _, _, _ = n, f, g, s, b, k, l
}`)
	wantInOrder(t, out,
		"N : Gada.Core.Ints.Int := 4;",
		"F : Long_Float := 3.5;",
		"G : Long_Float := 8.0;",
		`To_Unbounded_String ("ab")`,
		"B : Boolean := True;",
		"K : Gada.Core.Ints.Int := (-5);",
		"L : Gada.Core.Ints.Int := 6;")
}

// TestEmitFloatAndByteCompoundAssign: an untyped integer constant in a
// float context is spelled as an Ada real (`f += 2`), and ++/op= on a
// []byte element writes the vector with Replace_Element and wraps
// modulo 256 (review-tranche1, finding 7).
func TestEmitFloatAndByteCompoundAssign(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
func main() {
	f := 1.5
	f += 2
	if f == 1 {
		println(1)
	}
	bs := []byte("ab")
	bs[0]++
	bs[1] |= 32
	bs[1] = bs[0] - bs[1]
}`)
	wantInOrder(t, out,
		"F := F + 2.0;",
		"if F = 1.0 then",
		"Gada.Std.Bytes.Byte_Vectors.Replace_Element (Bs, 0 + 1, Character'Val (Gada.Core.Ints.Uint8'Pos (Gada.Core.Ints.Uint8 (Character'Pos (Gada.Std.Bytes.Byte_Vectors.Element (Bs, 0 + 1))) + 1)));",
		"Character'Val (Gada.Core.Ints.Uint8'Pos (Gada.Core.Ints.Uint8 (Character'Pos (Gada.Std.Bytes.Byte_Vectors.Element (Bs, 1 + 1))) or 32))",
		"Character'Val (Gada.Core.Ints.Uint8'Pos (Gada.Core.Ints.Uint8 (Character'Pos (Gada.Std.Bytes.Byte_Vectors.Element (Bs, 0 + 1))) - Gada.Core.Ints.Uint8 (Character'Pos (Gada.Std.Bytes.Byte_Vectors.Element (Bs, 1 + 1)))))")
}

func TestEmitByteShiftRejected(t *testing.T) {
	t.Parallel()
	_, err := goToAda(t, `package main
func main() {
	bs := []byte("ab")
	bs[0] <<= 1
}`)
	if err == nil || !strings.Contains(err.Error(), `byte operator "<<" is not supported yet`) {
		t.Fatalf("got %v", err)
	}
}

// TestEmitDeferArmsAndCapturesArguments: a defer statement evaluates
// its arguments into captures and arms its site; the closure runs the
// call only when armed (review-tranche1, finding 8).
func TestEmitDeferArmsAndCapturesArguments(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func k(flag int) {
	fmt.Println("start")
	x := 1
	if flag > 0 {
		defer fmt.Println("taken", x)
	}
	x = 2
}
func main() { k(1) }`)
	wantInOrder(t, out,
		"Gada_Defer_Armed_1 : Boolean := False;",
		"Gada_Defer_Arg_1 : Gada.Core.Ints.Int;",
		"procedure Gada_Defer_Closure_1 is",
		"if Gada_Defer_Armed_1 then",
		"Print (Gada_Defer_Arg_1);",
		"Gada_Defer_1 : Gada.Core.Defer.Defer_Block",
		"X : Gada.Core.Ints.Int := 1;",
		"if Flag > 0 then",
		"Gada_Defer_Arg_1 := X;",
		"Gada_Defer_Armed_1 := True;",
		"X := 2;")
}

func TestEmitDeferUnknownArgTypeRejected(t *testing.T) {
	t.Parallel()
	pkg := wrapPkg(&ir.Function{Name: "f", Body: []ir.Stmt{
		&ir.DeferStmt{Call: &ir.Call{Fun: idn("g"), Args: []ir.Expr{idn("x")}}},
	}})
	_, err := PackageFiles(pkg)
	if err == nil || !strings.Contains(err.Error(), "defer: the type of argument 1 is unknown") {
		t.Fatalf("got %v", err)
	}
}

// TestCalleePanicReachesUnhandledPanic: a panic raised in a callee of a
// main that does not itself panic or recover is still reported as a Go
// panic ("panic: <v>", exit 2), not as a runtime error.
func TestCalleePanicReachesUnhandledPanic(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
func boom(n int) {
	if n > 2 {
		panic(n)
	}
}
func main() {
	boom(3)
}`)
	wantInOrder(t, out,
		"with Gada.Core.Process;",
		"procedure Main is",
		"Gada_Panic_Base : constant Natural := Panic_Of_Any.Depth;",
		"exception",
		"when E : others =>",
		"Panic_Of_Any.Capture (E);",
		"Panic_Of_Any.Main_Exit (E, Gada_Panic_Base, Gada_Defer_Panicked);",
		"end Main;")
}

// TestMainDefersFinaliseBeforeCrashHandler: main's Defer_Blocks live in
// the inner block, so an escaping panic or runtime error runs them
// before Main's handler ends the process; a callee panic that main's
// deferred call recovered returns normally (Main_Exit returns) and,
// for a program owning runtime tasks, still ends through Exit_Main.
func TestMainDefersFinaliseBeforeCrashHandler(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "time"
func rescue() {
	if recover() != 0 {
		println("recovered")
	}
}
func work() {
	panic(7)
}
func main() {
	defer rescue()
	time.Sleep(time.Millisecond)
	work()
}`)
	wantInOrder(t, out,
		"procedure Main is",
		"begin",
		"declare",
		"Gada_Defer_1 : Gada.Core.Defer.Defer_Block",
		"begin",
		"exception",
		"Panic_Of_Any.Capture (E);",
		"raise;",
		"end;",
		"Gada.Core.Process.Exit_Main;",
		"exception",
		"when E : others =>",
		"Panic_Of_Any.Main_Exit (E, Gada_Panic_Base, Gada_Defer_Panicked);",
		"Gada.Core.Process.Exit_Main;",
		"end Main;")
	// The inner block already captured a runtime error: main's handler
	// must not capture it a second time.
	if strings.Count(out, "Panic_Of_Any.Capture (E);") != 1 {
		t.Fatalf("runtime error captured twice:\n%s", out)
	}
}

// `&^` qualifies its right operand with the kind, so `not (-8)`
// resolves among Gada.Core.Ints' overloads.
func TestEmitAndNotQualifiesOperand(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func main() {
	var f int8 = -16
	fmt.Println(f &^ -8)
}`)
	wantInOrder(t, out, "F and not Gada.Core.Ints.Int8'((-8))")
}

// TestDeferringFunctionRecoversThroughCallee: a non-main function with
// defers gets the recover wrapper whenever the program can panic, even
// though its own body names neither panic nor recover, so a panic its
// deferred callee recovered returns normally (with the zero result)
// instead of propagating to the caller.
func TestDeferringFunctionRecoversThroughCallee(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
func rescue() {
	if recover() != 0 {
		println("recovered")
	}
}
func risky() { panic(5) }
func value() int {
	defer rescue()
	risky()
	return 7
}
func main() {
	println(value())
}`)
	wantInOrder(t, out,
		"function Value return Gada.Core.Ints.Int is",
		"Gada_Panic_Base : constant Natural := Panic_Of_Any.Depth;",
		"begin",
		"declare",
		"Panic_Of_Any.Arm_Recover (Gada_Panic_Base);",
		"Rescue;",
		"Panic_Of_Any.Disarm_Recover;",
		"Panic_Of_Any.Deferred_Raise (E, Gada_Panic_Base, Gada_Defer_Panicked);",
		"Gada_Defer_1 : Gada.Core.Defer.Defer_Block",
		"begin",
		"Risky;",
		"Gada_Result := 7;",
		"return Gada_Result;",
		"Panic_Of_Any.Capture (E);",
		"end;",
		"exception",
		"when E : others =>",
		"Panic_Of_Any.Settle (E, Gada_Panic_Base, Gada_Defer_Panicked);",
		"return Gada_Result;",
		"end Value;")
	// Risky has no defers: it cannot recover, so it needs no handler.
	risky := out[strings.Index(out, "procedure Risky"):strings.Index(out, "end Risky;")]
	if strings.Contains(risky, "exception") {
		t.Fatalf("a function without defers got a panic handler:\n%s", risky)
	}
}

// TestRecoveredMultiResultZeroesUnnamedOuts: `return a, boom()` assigns
// the first out parameter before boom panics; after a recover Go returns
// zeros for every unnamed result, so the handler resets them all.
func TestRecoveredMultiResultZeroesUnnamedOuts(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
func rescue() {
	if recover() != 0 {
		println("recovered")
	}
}
func boom() int { panic(4) }
func pair() (int, int) {
	defer rescue()
	a := 9
	return a, boom()
}
func main() {
	a, b := pair()
	println(a, b)
}`)
	wantInOrder(t, out,
		"procedure Pair",
		"exception",
		"when E : others =>",
		"Panic_Of_Any.Settle (E, Gada_Panic_Base, Gada_Defer_Panicked);",
		"if not Gada_Returned then",
		"Gada_Result_1 := 0;",
		"Gada_Result_2 := 0;",
		"end Pair;")
}

// TestDeferringFunctionWithoutPanicKeepsPlainDefers: a program that can
// never panic keeps a deferring function's Defer_Blocks in its
// declarative part, with no exception handler.
func TestDeferringFunctionWithoutPanicKeepsPlainDefers(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
func done() { println("done") }
func work() {
	defer done()
	println("work")
}
func main() {
	work()
}`)
	wantInOrder(t, out,
		"procedure Work is",
		"Gada_Defer_1 : Gada.Core.Defer.Defer_Block",
		"begin",
		"end Work;")
	if strings.Contains(out, "Panic_Of_Any") {
		t.Fatalf("no panic in the program, yet a recover wrapper was emitted:\n%s", out)
	}
}

func TestEmitDiscardedSingleResultCall(t *testing.T) {
	t.Parallel()
	// Regression: `f()` as a statement emitted `F;`, which Ada rejects
	// ("cannot use call to function as a statement"); it lowers like
	// `_ = f()`.
	out := mustGoToAda(t, `package main
func f() int { return 3 }
func main() {
	f()
}`)
	wantInOrder(t, out,
		"declare",
		"Gada_Discard_1 : constant Gada.Core.Ints.Int := F;",
		"pragma Unreferenced (Gada_Discard_1);",
		"begin",
		"null;",
		"end;")
}

// A define after one initialised by a body statement (receive, comma-ok,
// out-call) must run after it, not in the declarative part.
func TestEmitDefinesAfterBodyInitKeepSourceOrder(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main

func pair() (int, int) { return 1, 2 }
func one() int         { return 1 }

func f(c chan int, d chan int) int {
	x := <-c
	bad := x
	k := 7
	n, ok := <-d
	a, b := pair()
	_, p := one(), one()
	if ok {
		return bad + k + n + a + b + p
	}
	return 0
}

func main() { println(f(make(chan int, 1), make(chan int, 1))) }
`)
	wantInOrder(t, out,
		"Bad : Gada.Core.Ints.Int;",
		"K : Gada.Core.Ints.Int := 7;",
		"P : Gada.Core.Ints.Int;",
		"begin",
		"Receive (C, X, Gada_Discard_OK);",
		"Bad := X;",
		"Receive (D, N, Ok);",
		"Pair (A, B);",
		": constant Gada.Core.Ints.Int := One;",
		"P := One;",
		"if Ok then")
}

// A queued initialiser reads the outer variable, not one a later define
// of the same Go block shadows it with, at the head of a body and inside
// one.
func TestEmitDefineShadowingQueuedReadOpensBlock(t *testing.T) {
	t.Parallel()
	for _, prefix := range []string{"", "c <- 1\n"} {
		out := mustGoToAda(t, `package main

var n = 5

func f(c chan int) int {
	`+prefix+`x := <-c
	y := n
	n := 100
	return x + y + n
}

func main() { println(f(make(chan int, 2))) }
`)
		wantInOrder(t, out, "Receive (C, X, Gada_Discard_OK);", "Y := N;", "declare", "N : Gada.Core.Ints.Int := 100;")
	}
}

// Queued string and slice defines are declared with their zero value and
// assigned after the receive.
func TestEmitQueuedStringAndSliceDefines(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main

func name() string { return "a" }
func list() []int  { return []int{1} }

func f(c chan int) int {
	x := <-c
	s := name()
	l := list()
	println(s)
	return x + l[0]
}

func main() { println(f(make(chan int, 1))) }
`)
	wantInOrder(t, out,
		`S : Ada.Strings.Unbounded.Unbounded_String := Ada.Strings.Unbounded.To_Unbounded_String ("");`,
		"begin",
		"Receive (C, X, Gada_Discard_OK);",
		"S := Ada.Strings.Unbounded.To_Unbounded_String (Name);",
		"L := List;")
}

// A deferred literal may capture a class-wide variable whose define has to
// stay behind a body statement: the Defer_Block goes into the block that
// declares it, in a function and in main.
func TestEmitDeferCaptureOfLateInterface(t *testing.T) {
	t.Parallel()
	const body = `{
	a, b := two()
	q := mk()
	defer func() { println(q.area()) }()
	println(a, b)
}
`
	for name, src := range map[string]string{"f": "func f() " + body + "func main() { f() }\n", "main": "func main() " + body} {
		pkg := mustTranslate(t, `package main

type shape interface{ area() int }
type square struct{ side int }

func (s square) area() int { return s.side }
func mk() shape            { return square{3} }
func two() (int, int)      { return 1, 2 }

`+src)
		files, err := PackageFiles(pkg)
		if err != nil {
			t.Fatalf("%s: emit: %v", name, err)
		}
		file := "main_types.adb"
		if name == "main" {
			file = "main.adb"
		}
		wantInOrder(t, files[file], "Two (A, B);", "declare", "Q : Shape'Class := Mk;", "Gada_Defer_1 :", "begin")
	}
}

// A capture the late run does not declare is still rejected.
func TestEmitDeferCaptureAfterStatementRejected(t *testing.T) {
	t.Parallel()
	pkg := mustTranslate(t, `package main

type shape interface{ area() int }
type square struct{ side int }

func (s square) area() int { return s.side }
func mk() shape            { return square{3} }

func f() {
	println(1)
	println(2)
	q := mk()
	defer func() { println(q.area()) }()
}

func main() { f() }
`)
	if _, err := PackageFiles(pkg); err == nil || !strings.Contains(err.Error(), "a deferred call reads `q`") {
		t.Fatalf("want the deferred-capture diagnostic, got %v", err)
	}
}

// A class-wide object cannot be declared without its value, so the
// define opens a block after the receive, at the head of a body and
// inside one.
func TestEmitInterfaceDefineAfterRecvOpensBlock(t *testing.T) {
	t.Parallel()
	for _, prefix := range []string{"", "c <- 1\n"} {
		pkg := mustTranslate(t, `package main

type shape interface{ area() int }
type square struct{ side int }

func (s square) area() int { return s.side }
func mk(n int) shape       { return square{n} }

func f(c chan int) int {
	`+prefix+`x := <-c
	s := mk(x)
	return s.area()
}

func main() { println(f(make(chan int, 1))) }
`)
		files, err := PackageFiles(pkg)
		if err != nil {
			t.Fatalf("emit: %v", err)
		}
		wantInOrder(t, files["main_types.adb"], "Receive (C, X, Gada_Discard_OK);", "declare", "S : Shape'Class := Mk (X);")
	}
}

// The stdlib ports' limited types cannot be assigned either.
func TestEmitLimitedDefineAfterRecvOpensBlock(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main

import (
	"crypto/hmac"
	"crypto/sha256"
)

func main() {
	c := make(chan int, 1)
	c <- 1
	x := <-c
	key := []byte("k")
	mac := hmac.New(sha256.New, key)
	mac.Write(key)
	println(x)
}
`)
	wantInOrder(t, out, "Key := ", "declare", "Mac : Gada.Std.Crypto.Hmac.Hmac := Gada.Std.Crypto.Hmac.New_K")
}
