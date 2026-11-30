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
		"Slices_Of_Integer.Set_Element (A, 1 + 1, Slices_Of_Integer.Element (A, 1 + 1) * 3);",
		"N := N rem 4;",
		"N := N / 2;",
		"N := N - 1;")
	if strings.Contains(out, "Gada.Core.Bits") {
		t.Errorf("no bitwise op: Gada.Core.Bits must not be withed:\n%s", out)
	}
}

func TestEmitBitwiseOpsUseCoreBits(t *testing.T) {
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
		"with Gada.Core.Bits;",
		"B := Gada.Core.Bits.Bit_And (B, 3);",
		"B := Gada.Core.Bits.Bit_Or (B, 4);",
		"B := Gada.Core.Bits.Bit_Xor (B, 5);",
		"B := Gada.Core.Bits.Bit_And_Not (B, 6);",
		"B := Gada.Core.Bits.Shift_Left (B, 7);",
		"B := Gada.Core.Bits.Shift_Right (B, 8);",
		"B := Gada.Core.Bits.Bit_Not (B);")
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
	wantInOrder(t, out, "X : Integer := 255;", "X := 15;", "X := 5;", "X := 1000;", "X := 15;")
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
		"X : Integer := 1;",
		"begin",
		"Print (X);",
		"if X > 0 then",
		"declare",
		"Y : Integer := X + 1;",
		"begin",
		"Print (Y);",
		"end;",
		"end if;",
		"for I in 0 .. 2 - 1 loop",
		"declare",
		"Z : Integer := I * 2;",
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
	wantInOrder(t, out, "declare", "V : Integer := 0;", "begin", "null;", "end;")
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
		"H : Integer := Half (X);",
		"begin",
		"if H > 0 then",
		"Print (H);",
		"else",
		"declare",
		"Q : Integer := H + 10;",
		"begin",
		"if Q > 5 then",
		"elsif H < -5 then",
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
		"N : Integer",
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
		"Discard_1 : constant Integer := F;",
		"pragma Unreferenced (Discard_1);",
		"begin",
		"null;",
		"end;",
		"null;",
		"Discard_2 : constant Integer := X + F;")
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
	if err != nil || !strings.Contains(out, "X : Integer := 1 + 2;") {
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
