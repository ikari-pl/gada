package emit

import (
	"strings"
	"testing"

	"github.com/gada-lang/gada/compiler/internal/ir"
)

// Non-escaping function literals as nested subprograms (closure.go;
// roadmap/09-language-completeness.md, closures item; conformance
// lang_closure, lang_panic_str, lang_closure_capture,
// lang_defer_recover_closure, lang_defer_named_result).

// A bound literal declares a nested subprogram named after the local,
// in the region its define sits in; calls are plain calls and the body
// writes the captured variable in place.
func TestFuncLitBound(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func main() {
	n := 0
	inc := func() { n++ }
	inc()
	fmt.Println(n)
	m := 1
	add := func(a int) int { return a + m }
	fmt.Println(add(2))
}`)
	wantInOrder(t, out,
		"N : Gada.Core.Ints.Int := 0;",
		"procedure Inc is", "N := N + 1;", "end Inc;",
		"begin", "Inc;",
		"declare", "M : Gada.Core.Ints.Int := 1;",
		"function Add (A : Gada.Core.Ints.Int) return Gada.Core.Ints.Int is",
		"return A + M;", "end Add;",
		"Print (Add (2));")
	if strings.Contains(out, "Inc :") {
		t.Errorf("a bound literal must not declare a variable:\n%s", out)
	}
}

// An immediately called literal is declared in a block around the
// statement that calls it, or just before the define it initialises,
// which then leaves the head of the body.
func TestFuncLitImmediate(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func f(k int) int {
	x := func() int { return k * 2 }()
	return x
}
func main() {
	s := "a"
	func(t string) { s = s + t }("b")
	fmt.Println(s, f(4))
}`)
	wantInOrder(t, out,
		"function F (K : Gada.Core.Ints.Int) return Gada.Core.Ints.Int is", "begin",
		"declare", "function Gada_Lit_1 return Gada.Core.Ints.Int is", "return K * 2;",
		"X : Gada.Core.Ints.Int := Gada_Lit_1;",
		"declare", "procedure Gada_Lit_2 (T : String) is",
		"S := Ada.Strings.Unbounded.To_Unbounded_String (Ada.Strings.Unbounded.To_String (S) & T);",
		"begin", `Gada_Lit_2 ("b");`, "end;")
}

// A deferred literal is declared with its defer site and called by the
// site's closure; one that calls recover() itself gets the recover
// token armed for it.
func TestFuncLitDeferRecover(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func safeDiv(a, b int) (q, code int) {
	defer func() {
		if r := recover(); r != nil {
			code = 7
		}
	}()
	return a / b, 0
}
func main() { fmt.Println(safeDiv(1, 0)) }`)
	wantInOrder(t, out,
		"procedure Gada_Lit_1 is",
		"Gada_Recover_Token : constant Natural := Panic_Of_Any.Take_Recover_Token;",
		"end Gada_Lit_1;",
		"procedure Gada_Defer_Closure_1 is",
		"Panic_Of_Any.Arm_Recover (Gada_Panic_Base);", "Gada_Lit_1;", "Panic_Of_Any.Disarm_Recover;")
}

// A single named result is read after the deferred calls ran: the body
// runs in a block inside a loop that `return` leaves.
func TestFuncLitNamedSingleResult(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func double() (n int) {
	defer func() { n *= 2 }()
	if n > 5 {
		return
	}
	return 21
}
func main() { fmt.Println(double()) }`)
	wantInOrder(t, out,
		"function Double return Gada.Core.Ints.Int is", "N : Gada.Core.Ints.Int := 0;", "begin",
		"Gada_Body_1 : loop", "declare", "procedure Gada_Lit_1 is",
		"begin", "Gada_Defer_Armed_1 := True;",
		"if N > 5 then", "exit Gada_Body_1;", "end if;",
		"N := 21;", "exit Gada_Body_1;",
		"end;", "exit Gada_Body_1;", "end loop Gada_Body_1;", "return N;", "end Double;")
}

// A deferred call that reads a variable declared after the head of the
// body gets that variable hoisted to the declarative region, unless an
// earlier statement mentions the name or the define has another shape.
func TestFuncLitDeferHoist(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func main() {
	fmt.Println("start")
	y := 2
	defer func() { fmt.Println(y) }()
	y = 3
}`)
	wantInOrder(t, out, "Y : Gada.Core.Ints.Int", "procedure Gada_Lit_1 is",
		"Print (\"start\");", "Y := 2;", "Gada_Defer_Armed_1 := True;", "Y := 3;")
	for _, c := range []struct{ name, src string }{
		{"bound literal", `package main
import "fmt"
func main() {
	fmt.Println("a")
	done := func() { fmt.Println("done") }
	defer done()
}`},
		{"mentioned in a literal before", `package main
import "fmt"
var y = 1
func main() {
	fmt.Println("a")
	func() { fmt.Println(y) }()
	y := 2
	defer func() { fmt.Println(y) }()
}`},
		{"mentioned before", `package main
import "fmt"
var y = 1
func main() {
	fmt.Println(y)
	y := 2
	defer func() { fmt.Println(y) }()
}`},
	} {
		if _, err := goToAda(t, c.src); err == nil || !strings.Contains(err.Error(), "declared after the first statement") {
			t.Errorf("%s: got %v", c.name, err)
		}
	}
}

// Literals nested in literals, a goroutine started from a literal, and
// a literal with its own defers and multiple results.
func TestFuncLitNested(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func worker(c chan int) { c <- 1 }
func main() {
	a := 1
	f := func(b int) int {
		g := func(c int) int { return a + b + c }
		return g(10)
	}
	fmt.Println(f(100))
	ch := make(chan int)
	func() { go worker(ch) }()
	v := <-ch
	fmt.Println(v)
	q, r := func(x, y int) (int, int) {
		defer fmt.Println("split")
		return x / y, x % y
	}(7, 2)
	fmt.Println(q, r)
}`)
	wantInOrder(t, out,
		"function F (B : Gada.Core.Ints.Int) return Gada.Core.Ints.Int is",
		"function G (C : Gada.Core.Ints.Int) return Gada.Core.Ints.Int is", "return (A + B) + C;",
		"procedure Gada_Lit_1 is", "Gada.Async.Scheduler.Spawn",
		"procedure Gada_Lit_2 (X : Gada.Core.Ints.Int; Y : Gada.Core.Ints.Int; Gada_Result_1 : out Gada.Core.Ints.Int; Gada_Result_2 : out Gada.Core.Ints.Int) is",
		"Gada_Lit_2 (7, 2, Q, R);")
}

// Positions no declaration can be placed for are rejected loudly.
func TestFuncLitUnsupportedPositions(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, src, want string }{
		{"for condition", `package main
func main() {
	for i := 0; func() bool { return i < 3 }(); i++ {
	}
}`, "for clause"},
		{"for init", `package main
func main() {
	for i := func() int { return 0 }(); i < 3; i++ {
	}
}`, "for clause"},
		{"select", `package main
func main() {
	c := make(chan int, 1)
	select {
	case c <- func() int { return 1 }():
	}
}`, "select case"},
	} {
		if _, err := goToAda(t, c.src); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want %q", c.name, err, c.want)
		}
	}
	// A literal reaching an expression no statement declared it for
	// (only hand-built IR can) is an internal error, not bad Ada.
	lit := &ir.FuncLit{Name: ir.FuncLitName(1)}
	e := newEmitter("main", &ir.File{})
	if e.emitLitRef(lit); e.err == nil || !strings.Contains(e.err.Error(), "internal error") {
		t.Errorf("undeclared literal: got %v", e.err)
	}
	// A literal as a goroutine's callee (only hand-built IR: the
	// translator rejects it as escaping) is refused, not lowered to an
	// entry point that would need the spawning frame.
	_, err := emitMainErr(&ir.GoStmt{Call: &ir.Call{Fun: lit}})
	if err == nil || !strings.Contains(err.Error(), "goroutine's callee must be a top-level function") {
		t.Errorf("go literal: got %v", err)
	}
}

// The statement shapes that carry an immediately called literal each
// get it declared around them.
func TestFuncLitStatementShapes(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
type T interface{ M() }
func main() {
	n := 0
	fmt.Println("x")
	n = func() int { return 1 }()
	if func() bool { return n > 0 }() {
		fmt.Println("pos")
	}
	if fmt.Println("i"); func() bool { return true }() {
		n++
	}
	if v := func() int { return 2 }(); v > func() int { return 1 }() {
		fmt.Println(v)
	}
	for range func() int { return 2 }() {
		n++
	}
	c := make(chan int, 1)
	c <- func() int { return 3 }()
	v := <-c
	fmt.Println(v, n)
	defer fmt.Println(func() int { return 4 }())
	var t T
	switch t.(type) {
	}
	_ = t
}`)
	for i := 1; i <= 8; i++ {
		if !strings.Contains(out, "Gada_Lit_"+string(rune('0'+i))) {
			t.Errorf("literal %d not emitted:\n%s", i, out)
		}
	}
}

// The pre-pass sees inside literal bodies: a string local declared only
// in a literal still pulls in Ada.Strings.Unbounded, and a literal
// returning a string from a panic frame keeps its result slot.
func TestFuncLitPrepass(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func main() {
	func() {
		s := "x"
		s = s + "y"
		fmt.Println(s)
	}()
	fmt.Println(func() string {
		defer func() { recover() }()
		panic("p")
	}())
}`)
	wantInOrder(t, out, "with Ada.Strings.Unbounded;", "Gada_Result : Ada.Strings.Unbounded.Unbounded_String;")
}

// litCalleeRecovers looks through an immediate literal and a bound one.
func TestLitCalleeRecovers(t *testing.T) {
	t.Parallel()
	rec := &ir.FuncLit{Body: []ir.Stmt{&ir.BuiltinCall{Name: "recover"}}}
	if r, ok := litCalleeRecovers(&ir.Call{Fun: rec}); !r || !ok {
		t.Error("immediate literal calling recover")
	}
	if r, ok := litCalleeRecovers(&ir.Call{Fun: &ir.Ident{Name: "h"}, Lit: &ir.FuncLit{}}); r || !ok {
		t.Error("bound literal not calling recover")
	}
	if _, ok := litCalleeRecovers(&ir.Call{Fun: &ir.Ident{Name: "h"}}); ok {
		t.Error("plain call")
	}
	if boundLit(&ir.Assign{Define: true, LHS: []ir.Expr{&ir.Ident{Name: "x"}}, RHS: []ir.Expr{&ir.Lit{}}}) != nil {
		t.Error("boundLit of a non-literal define")
	}
}

// TestNamedResultHiddenByInnerDeclaration: a `return x` whose operand
// is an inner variable named like a result stores it through the
// result's reserved alias, which the inner declaration cannot hide
// (resultalias.go). Regression for `Code := Code;` returning the stale
// outer result.
func TestNamedResultHiddenByInnerDeclaration(t *testing.T) {
	cases := []struct {
		name, src string
		want      []string
	}{
		{"single+defer", `package p
func check(v int) int { return v }
func cleanup() {}
func Run(v int) (code int) {
	defer cleanup()
	if code := check(v); code != 0 {
		return code
	}
	return 0
}`, []string{"Gada_Named_1 renames Code;", "Gada_Named_1 := Code;"}},
		{"multi", `package p
func cleanup() {}
func P() (a, b int) {
	defer cleanup()
	for _, a := range []int{1} {
		return a, 4
	}
	return 0, 0
}`, []string{"Gada_Named_1 renames A;", "Gada_Named_1 := Gada_Ret_1;"}},
		{"type switch and select bindings", `package p
type I interface{ M() }
type T struct{ k int }
func (T) M() {}
func Q(x I, c chan int) (v int, ok bool) {
	switch v := x.(type) {
	case T:
		return v.k, true
	}
	select {
	case ok := <-c:
		_ = ok
	}
	return 0, false
}`, []string{"Gada_Named_1 renames V;", "Gada_Named_2 renames Ok;"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, err := goToAda(t, c.src)
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range c.want {
				if !strings.Contains(out, w) {
					t.Errorf("missing %q in:\n%s", w, out)
				}
			}
		})
	}
	// A result no inner block redeclares keeps its plain name.
	out := mustGoToAda(t, `package p
func cleanup() {}
func R(v int) (code int) {
	defer cleanup()
	return v
}`)
	if strings.Contains(out, "Gada_Named_") {
		t.Errorf("unexpected alias in:\n%s", out)
	}
}
