package emit

import (
	"strings"
	"testing"

	"github.com/gada-lang/gada/compiler/internal/ir"
)

// Package initialisation runs before main's body: call-initialised
// vars in InitOrder, then every init func in source order; main's head
// defines that read package state stay in the body, after it.
func TestEmitInitFuncsRunBeforeMain(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
var g = 1
var b = f()
var a = 10
func f() int { return a + 1 }
func init() { g++ }
func init() { g = g * 10 }
func main() {
	k := 3
	first := g
	fmt.Println(first, k, b)
}`)
	wantInOrder(t, out,
		"G : Gada.Core.Ints.Int := 1;",
		"A : Gada.Core.Ints.Int := 10;",
		"B : Gada.Core.Ints.Int := 0;",
		"procedure Gada_Init_1 is",
		"G := G + 1;",
		"procedure Gada_Init_2 is",
		"K : Gada.Core.Ints.Int := 3;",
		"begin",
		"B := F;",
		"Gada_Init_1;",
		"Gada_Init_2;",
		"First : Gada.Core.Ints.Int := G;")
}

// Without package initialisation main's head defines stay in its
// declarative part.
func TestEmitMainDeclsWithoutPackageInit(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
var g = 1
func two() int { return 2 }
func main() {
	first := g
	second := two()
	fmt.Println(first, second)
}`)
	// They stay declarations (initialised as they elaborate), in the
	// block at the head of Main's body since Two can raise.
	wantInOrder(t, out, "end Two;", "begin", "declare",
		"First : Gada.Core.Ints.Int := G;",
		"Second : Gada.Core.Ints.Int := Two;",
		"begin", "Print (First);")
}

// A non-main package calls its init funcs in the body's elaboration.
func TestEmitInitFuncsInLibraryPackage(t *testing.T) {
	t.Parallel()
	pkg := mustTranslate(t, `package lib
var n int
func init() { n = 7 }
func Get() int { return n }`)
	files, err := PackageFiles(pkg)
	if err != nil {
		t.Fatalf("emit: %v", err)
	}
	wantInOrder(t, files["main.adb"], "procedure Gada_Init_1 is", "N := 7;", "begin", "Gada_Init_1;", "end Lib;")
}

// Regression (lang_main_head_panic): a head define of main whose
// initialiser can raise elaborates in a block at the head of Main's
// body, inside main's crash handler; with main's deferred calls in
// their own capturing block, the handler captures only an error raised
// while the head defines elaborate (Gada_Main_Head). Defines that
// cannot raise stay in Main's declarative part.
func TestEmitMainRaisingHeadDefinesInsideHandler(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func rec() { fmt.Println(recover()) }
func boom() int { panic("boom") }
func main() {
	x := boom()
	defer rec()
	fmt.Println(x)
}`)
	wantInOrder(t, out,
		"procedure Main is",
		"Gada_Main_Head : Boolean := True;",
		"begin",
		"declare",
		"X : Gada.Core.Ints.Int := Boom;",
		"begin",
		"Gada_Main_Head := False;",
		"Gada_Defer_Armed_1 := True;",
		"end;",
		"end;",
		"exception",
		"if Gada_Main_Head then",
		"Panic_Of_Any.Capture (E);",
		"end if;",
		"Panic_Of_Any.Main_Exit (E, Gada_Panic_Base, Gada_Defer_Panicked);")
	safe := mustGoToAda(t, `package main
import "fmt"
func main() {
	x := 1
	y := x + 2
	fmt.Println(y)
}`)
	wantInOrder(t, safe, "procedure Main is", "X : Gada.Core.Ints.Int := 1;", "begin", "Print (Y);")
	if strings.Contains(safe, "declare") {
		t.Errorf("defines that cannot raise stay in Main's declarative part:\n%s", safe)
	}
}

// mayRaise classifies head-define initialisers: calls, indexing,
// division, shifts, receives, pointer dereferences and panic can raise;
// literals, names, wrapping arithmetic, conversions, the other
// builtins, struct fields and stdlib package members cannot.
func TestMayRaise(t *testing.T) {
	t.Parallel()
	e := newEmitter("main", &ir.File{})
	e.stdlibImports = map[string]string{"time": "Gada.Std.Time"}
	e.localTypes = map[string]ir.Type{}
	e.localTypes["p"] = &ir.PointerType{Elem: &ir.NamedType{Name: "T"}}
	e.localTypes["v"] = &ir.NamedType{Name: "T"}
	for _, c := range []struct {
		x    ir.Expr
		want bool
	}{
		{litInt("1"), false},
		{idn("v"), false},
		{&ir.BinOp{Op: "+", X: idn("a"), Y: litInt("1")}, false},
		{&ir.BinOp{Op: "/", X: idn("a"), Y: idn("b")}, true},
		{&ir.BinOp{Op: "<<", X: idn("a"), Y: idn("b")}, true},
		{&ir.Call{Fun: idn("f")}, true},
		{&ir.IndexExpr{X: idn("s"), Index: litInt("0")}, true},
		{&ir.Convert{X: idn("a"), To: &ir.IntType{Kind: "int8"}}, false},
		{&ir.BuiltinCall{Name: "len", Args: []ir.Expr{idn("s")}}, false},
		{&ir.BuiltinCall{Name: "append", Args: []ir.Expr{idn("s"), litInt("1")}}, false},
		{&ir.BuiltinCall{Name: "recover"}, false},
		{&ir.BuiltinCall{Name: "panic", Args: []ir.Expr{litInt("1")}}, true},
		{&ir.Selector{X: idn("time"), Sel: "Second"}, false},
		{&ir.Selector{X: idn("v"), Sel: "X"}, false},
		{&ir.Selector{X: idn("p"), Sel: "X"}, true},
		{&ir.Selector{X: &ir.Selector{X: idn("v"), Sel: "Y"}, Sel: "X"}, true},
	} {
		if got := e.mayRaise(c.x); got != c.want {
			t.Errorf("mayRaise(%#v) = %v, want %v", c.x, got, c.want)
		}
	}
}
