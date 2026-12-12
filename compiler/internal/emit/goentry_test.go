package emit

import (
	"regexp"
	"strings"
	"testing"

	"github.com/gada-lang/gada/compiler/internal/ir"
)

// goScaffoldLine matches a declaration of go-statement scaffolding:
// the entry point, its argument record and its allocator.
var goScaffoldLine = regexp.MustCompile(`(?m)^( *)(procedure Gada_Go_|type Gada_Go_|function Gada_Allocate_Closure_|function Gada_Closure_Addr_)`)

// wantGoScaffoldOutermost asserts every go-statement scaffolding
// declaration in unit sits in the unit's outermost declarative region
// (one indent step: `procedure Main is` or `package body X is`), never
// in a subprogram nested in it. An entry point nested in the spawning
// function would be reached through a descriptor (or trampoline) in
// that function's frame, which is gone once the function returns —
// possibly before the goroutine runs (SIGSEGV on x86-64 Linux).
func wantGoScaffoldOutermost(t *testing.T, unit string, wantDecls ...string) {
	t.Helper()
	found := goScaffoldLine.FindAllStringSubmatch(unit, -1)
	if len(found) == 0 {
		t.Fatalf("no go scaffolding emitted:\n%s", unit)
	}
	for _, m := range found {
		if m[1] != "   " {
			t.Errorf("go scaffolding nested below the outermost region (indent %d): %q\n%s", len(m[1]), strings.TrimSpace(m[0]), unit)
		}
	}
	for _, d := range wantDecls {
		if !strings.Contains(unit, "\n   "+d+"\n") {
			t.Errorf("missing outermost declaration %q:\n%s", d, unit)
		}
	}
}

func TestGoEntryHoistedOutOfHelper(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
var done = make(chan int)
func worker(ch chan int, v int) { ch <- v }
func ping() { done <- 1 }
func start(ch chan int) { go worker(ch, 1) }
func startNoArg() { go ping() }
func main() {
	ch := make(chan int)
	start(ch)
	a := <-ch
	startNoArg()
	d := <-done
	fmt.Println(a, d)
}`)
	wantGoScaffoldOutermost(t, out,
		"procedure Gada_Go_Worker_1;", "procedure Gada_Go_Worker_1 is",
		"procedure Gada_Go_Closure_2;", "procedure Gada_Go_Closure_2 is")
	// The spawning helper keeps only its Spawn slot and the Spawn.
	wantInOrder(t, flattenSpaces(out),
		"procedure Start (Ch : Channels_Of_Int.Channel) is",
		"Gada_Unused_G : Gada.Async.Scheduler.Goroutine_Id; begin",
		"Gada_Unused_G := Gada.Async.Scheduler.Spawn (Gada_Go_Worker_1'Unrestricted_Access, Gada_Allocate_Closure_1 (Ch, 1));",
		"end Start;")
}

func TestGoEntryHoistedOutOfLiteral(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func worker(ch chan int) { ch <- 7 }
func helper(ch chan int) { func() { go worker(ch) }() }
func main() {
	ch := make(chan int)
	func() { go worker(ch) }()
	a := <-ch
	helper(ch)
	b := <-ch
	fmt.Println(a, b)
}`)
	wantGoScaffoldOutermost(t, out,
		"procedure Gada_Go_Worker_1 is", "procedure Gada_Go_Worker_2 is")
}

// In the interface-bearing layout the helpers live in the library-level
// Main_Types body, whose scaffolding needs no static link at all;
// main's own go statements keep theirs in Main.
func TestGoEntryHoistedInterfaceLayout(t *testing.T) {
	t.Parallel()
	pkg := mustTranslate(t, `package main
import "fmt"
type shape interface{ area() int }
type square struct{ side int }
func (s square) area() int { return s.side * s.side }
func worker(ch chan int, v int) { ch <- v }
func start(ch chan int, s shape) { go worker(ch, s.area()) }
func main() {
	ch := make(chan int)
	start(ch, square{side: 2})
	a := <-ch
	func() { go worker(ch, 9) }()
	b := <-ch
	fmt.Println(a, b)
}`)
	files, err := PackageFiles(pkg)
	if err != nil {
		t.Fatalf("emit: %v", err)
	}
	wantGoScaffoldOutermost(t, files["main_types.adb"], "procedure Gada_Go_Worker_1 is")
	wantGoScaffoldOutermost(t, files["main.adb"], "procedure Gada_Go_Worker_2 is")
	if strings.Contains(files["main_types.adb"], "Gada_Go_Worker_2") || strings.Contains(files["main.adb"], "procedure Gada_Go_Worker_1") {
		t.Errorf("scaffolding emitted in the wrong unit:\nmain_types.adb:\n%s\nmain.adb:\n%s", files["main_types.adb"], files["main.adb"])
	}
}

// A goroutine callee that would need the spawning frame is rejected,
// not lowered to an entry point that reads a dead frame.
func TestGoEntryRejectsFrameCallee(t *testing.T) {
	t.Parallel()
	const want = "goroutine's callee must be a top-level function"
	for _, c := range []struct {
		name string
		body []ir.Stmt
	}{
		{"method value", []ir.Stmt{&ir.GoStmt{Call: &ir.Call{
			Fun: &ir.Selector{X: &ir.Ident{Name: "s"}, Sel: "Run"}}}}},
		{"function-typed local", []ir.Stmt{
			&ir.Assign{Define: true, LHS: []ir.Expr{&ir.Ident{Name: "f"}}, RHS: []ir.Expr{litInt("1")}},
			&ir.GoStmt{Call: &ir.Call{Fun: &ir.Ident{Name: "f"}}},
		}},
		{"with arguments, non-ident callee", []ir.Stmt{&ir.GoStmt{Call: &ir.Call{
			Fun: &ir.Selector{X: &ir.Ident{Name: "s"}, Sel: "Run"}, Args: []ir.Expr{litInt("1")}}}}},
	} {
		if _, err := emitMainErr(c.body...); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", c.name, err, want)
		}
	}
	// A package-level variable is a function value, not a function.
	pkg := wrapPkg(&ir.Function{Name: "f", Body: []ir.Stmt{&ir.GoStmt{Call: &ir.Call{Fun: &ir.Ident{Name: "g"}}}}})
	pkg.Files[0].Decls = append([]ir.Decl{&ir.VarDecl{Name: "g", Type: &ir.IntType{}}}, pkg.Files[0].Decls...)
	if _, err := PackageFiles(pkg); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("package-level variable: got %v, want %q", err, want)
	}
}

// A method sharing a plain function's name does not displace it as the
// goroutine callee whose parameters shape the argument record.
func TestGoEntryMethodNamesakeKeepsFunction(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
type T struct{ n int }
func worker(ch chan int, v int) { ch <- v }
func (t T) worker() {}
func main() {
	ch := make(chan int)
	go worker(ch, 3)
	a := <-ch
	fmt.Println(a)
}`)
	wantInOrder(t, flattenSpaces(out),
		"type Gada_Go_Closure_1 is record Ch : Channels_Of_Int.Channel; V : Gada.Core.Ints.Int; end record;")
}

// A standard-library callee reads no frame either, so `go pkg.F()`
// gets a hoisted entry point too.
func TestGoEntryStdlibCallee(t *testing.T) {
	t.Parallel()
	out := emitMain(t, []string{"runtime"},
		&ir.GoStmt{Call: &ir.Call{Fun: &ir.Selector{X: idn("runtime"), Sel: "Gosched"}}})
	wantInOrder(t, flattenSpaces(out),
		"package body P is procedure Gada_Go_Closure_1; procedure Main is",
		"end Main; procedure Gada_Go_Closure_1 is begin Gada.Std.Runtime.Gosched; end Gada_Go_Closure_1; end P;")
}

// A callee parameter type the emitter cannot name stops the build at
// the hoisted declarations, before any body is emitted.
func TestGoEntryParamTypeError(t *testing.T) {
	t.Parallel()
	pkg := wrapPkg(
		&ir.Function{Name: "g", Params: []*ir.Param{{Name: "x", Type: &ir.NamedType{Name: "Nope"}}}},
		&ir.Function{Name: "f", Body: []ir.Stmt{&ir.GoStmt{Call: &ir.Call{Fun: idn("g"), Args: []ir.Expr{litInt("1")}}}}},
	)
	if _, err := PackageFiles(pkg); err == nil || !strings.Contains(err.Error(), "Nope") {
		t.Errorf("got %v, want an error naming the unknown type", err)
	}
}

// An argument-less builtin (`go recover()`, legal Go) needs no frame.
func TestGoEntryBuiltinCallee(t *testing.T) {
	t.Parallel()
	out, err := emitMainErr(&ir.GoStmt{Call: &ir.BuiltinCall{Name: "recover"}})
	if err != nil {
		t.Fatalf("emit: %v", err)
	}
	wantGoScaffoldOutermost(t, out, "procedure Gada_Go_Closure_1;", "procedure Gada_Go_Closure_1 is")
}
