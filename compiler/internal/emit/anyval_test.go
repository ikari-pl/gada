package emit

import (
	"bytes"
	"strings"
	"testing"

	"github.com/gada-lang/gada/compiler/internal/ir"
)

// Regression tests for Go's panic(any)/recover() values and the panic
// frame protocol (anyval.go; roadmap/09-language-completeness.md,
// panic(any)/recover() item; conformance lang_recover_no_panic,
// lang_recover_indirect, lang_recover_nested_defer, lang_panic_in_defer,
// lang_repanic_in_defer, lang_recover_runtime_error).

// recover() is a Go `any`: nil checks, comparisons with boxed values,
// printing, and every panic argument kind box through
// Gada.Std.Any_Values.
func TestAnyRecoverValue(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import (
	"errors"
	"fmt"
)
func show() {
	r := recover()
	fmt.Println("got", r)
	if r != nil && r != 3 && r == "x" {
		fmt.Println("x")
	}
	if nil == r {
		fmt.Println("nil")
	}
}
func a() { defer show(); panic(3) }
func b() { defer show(); panic("x") }
func c() { defer show(); panic(errors.New("e")) }
func d() { defer show(); panic(nil) }
func e() { defer show(); panic(2.5) }
func f() { defer show(); panic(true) }
func g() { defer show(); panic(int64(7)) }
func h() {
	defer show()
	r := recover()
	panic(r)
}
func main() {
	a()
	b()
	c()
	d()
	e()
	f()
	g()
	h()
	fmt.Println(recover())
}`)
	wantInOrder(t, out,
		"with Gada.Std.Any_Values;",
		"package Panic_Of_Any is new Gada.Core.Panic",
		"procedure Show is",
		"Gada_Recover_Token : constant Natural := Panic_Of_Any.Take_Recover_Token;",
		"R : Gada.Std.Any_Values.Any_Value := Panic_Of_Any.Recover (Gada_Recover_Token);",
		"Print (Gada.Std.Any_Values.Image (R));",
		`(not Gada.Std.Any_Values.Is_Nil (R))`,
		`(not Gada.Std.Any_Values."=" (R, Gada.Std.Any_Values.To_Any (Gada.Core.Ints.Int'(3))))`,
		`(Gada.Std.Any_Values."=" (R, Gada.Std.Any_Values.To_Any ("x")))`,
		"if Gada.Std.Any_Values.Is_Nil (R) then",
		"Panic_Of_Any.Do_Panic (Gada.Std.Any_Values.To_Any (Gada.Core.Ints.Int'(3)));",
		`Panic_Of_Any.Do_Panic (Gada.Std.Any_Values.To_Any ("x"));`,
		// An error (or `any`) operand may be nil: panic(nil) at run time.
		"Panic_Of_Any.Do_Panic (Gada.Std.Any_Values.Panic_Value (Gada.Std.Any_Values.To_Any (Gada.Std.Errors.New_K",
		`Panic_Of_Any.Do_Panic (Gada.Std.Any_Values.From_Runtime_Error ("runtime error: panic called with nil argument"));`,
		"Panic_Of_Any.Do_Panic (Gada.Std.Any_Values.To_Any (2.5));",
		"Panic_Of_Any.Do_Panic (Gada.Std.Any_Values.To_Any (True));",
		"Panic_Of_Any.Do_Panic (Gada.Std.Any_Values.To_Any (Gada.Core.Ints.Int64'(7)));",
		// h re-panics an `any` as is, unless it is nil.
		"Panic_Of_Any.Do_Panic (Gada.Std.Any_Values.Panic_Value (R));",
		// main calls recover() directly: it takes the token too (never
		// armed, so Go's nil).
		"Gada_Recover_Token : constant Natural := Panic_Of_Any.Take_Recover_Token;",
		"Print (Gada.Std.Any_Values.Image (Panic_Of_Any.Recover (Gada_Recover_Token)));")
}

// Go's rule: only the deferred function itself may recover. Its closure
// arms the token; a deferred function that does not call recover()
// (whose helper does) gets no Arm, and `defer recover()` stops nothing.
func TestRecoverTokenArmedOnlyForDirectCallee(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func helper() { fmt.Println(recover()) }
func rescue() { helper() }
func f() {
	defer rescue()
	panic(5)
}
func g() {
	defer recover()
	panic(6)
}
func main() {
	f()
	g()
}`)
	if strings.Contains(out, "Arm_Recover") {
		t.Fatalf("a deferred function that does not call recover() itself armed the token:\n%s", out)
	}
	wantInOrder(t, out,
		"procedure Helper is",
		"Gada_Recover_Token : constant Natural := Panic_Of_Any.Take_Recover_Token;",
		"procedure Rescue is",
		"procedure G is",
		"if Gada_Defer_Armed_1 then",
		"null;",
		"end if;")
}

// A bare recover() statement recovers and drops the value.
func TestRecoverStatement(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
func rescue() { recover() }
func f() {
	defer rescue()
	panic(1)
}
func main() { f() }`)
	wantInOrder(t, out,
		"procedure Rescue is",
		"Gada_Recover_Token : constant Natural := Panic_Of_Any.Take_Recover_Token;",
		"Gada_Recovered : constant Gada.Std.Any_Values.Any_Value := Panic_Of_Any.Recover (Gada_Recover_Token);",
		"pragma Unreferenced (Gada_Recovered);",
		"procedure F is",
		"Panic_Of_Any.Arm_Recover (Gada_Panic_Base);",
		"Rescue;",
		"Panic_Of_Any.Disarm_Recover;")
}

// A Go function may end in panic(...) without a return; its Ada body
// still needs one.
func TestPanicTerminatedFunctionGetsReturn(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
func boom() int { panic(4) }
func named() (n int) { n = 2; panic(n) }
func main() {
	_ = boom()
	_ = named()
}`)
	wantInOrder(t, out,
		"function Boom return Gada.Core.Ints.Int is",
		"Panic_Of_Any.Do_Panic",
		"return 0;",
		"end Boom;",
		"function Named return Gada.Core.Ints.Int is",
		"Panic_Of_Any.Do_Panic (Gada.Std.Any_Values.To_Any (N));",
		"return N;",
		"end Named;")
}

// Type assertions and type switches on an `any`.
func TestAnyTypeAssertions(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func show() {
	r := recover()
	n := r.(int)
	s, ok := r.(string)
	e, isErr := r.(error)
	b, isB := r.(byte)
	_, isI := r.(int8)
	x, isX := r.(float64)
	fmt.Println(n, s, ok, isErr, isB, isX, x, isI)
	_ = e
	_ = b
	switch v := r.(type) {
	case int32:
		fmt.Println(v)
	case string:
		fmt.Println(v)
	case error:
		_ = v
	case bool:
		_ = v
	default:
		fmt.Println(v)
	}
	switch r.(type) {
	default:
		fmt.Println("only default")
	}
	switch v := r.(type) {
	default:
		fmt.Println(v)
	}
	switch r.(type) {
	}
}
func f() {
	defer show()
	panic(1)
}
func main() { f() }`)
	wantInOrder(t, out,
		"N : Gada.Core.Ints.Int := Gada.Std.Any_Values.As_Int (R);",
		"S : Ada.Strings.Unbounded.Unbounded_String;",
		"Ok : Boolean;",
		"E : Gada.Std.Errors.Error_Access := null;",
		"IsErr : Boolean;",
		"B : Character := Character'Val (0);",
		"X : Long_Float := 0.0;",
		"Ok := Gada.Std.Any_Values.Has_Type (R, Gada.Std.Any_Values.String_Type);",
		"if Ok then",
		"S := Ada.Strings.Unbounded.To_Unbounded_String (Gada.Std.Any_Values.As_String (R));",
		"IsErr := Gada.Std.Any_Values.Has_Type (R, Gada.Std.Any_Values.Error_Type);",
		"E := Gada.Std.Any_Values.As_Error (R);",
		"IsB := Gada.Std.Any_Values.Has_Type (R, Gada.Std.Any_Values.Uint8_Type);",
		"B := Gada.Std.Any_Values.As_Byte (R);",
		"IsI := Gada.Std.Any_Values.Has_Type (R, Gada.Std.Any_Values.Int8_Type);",
		"IsX := Gada.Std.Any_Values.Has_Type (R, Gada.Std.Any_Values.Float64_Type);",
		"if Gada.Std.Any_Values.Has_Type (R, Gada.Std.Any_Values.Int32_Type) then",
		"V : Gada.Core.Ints.Int32 := Gada.Std.Any_Values.As_Int32 (R);",
		"elsif Gada.Std.Any_Values.Has_Type (R, Gada.Std.Any_Values.String_Type) then",
		"V : String := Gada.Std.Any_Values.As_String (R);",
		"elsif Gada.Std.Any_Values.Has_Type (R, Gada.Std.Any_Values.Error_Type) then",
		"elsif Gada.Std.Any_Values.Has_Type (R, Gada.Std.Any_Values.Bool_Type) then",
		"else",
		"V : Gada.Std.Any_Values.Any_Value := R;",
		"Print (Gada.Std.Any_Values.Image (V));",
		"end if;",
		`Print ("only default");`,
		"V : Gada.Std.Any_Values.Any_Value := R;",
		"null;")
}

// Values GADA's `any` does not model yet are rejected loudly, never
// miscompiled.
func TestAnyUnsupportedRejected(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, src, want string }{
		{"box struct", `package main
type T struct{ X int }
func main() { panic(T{X: 1}) }`, "converting a value of type T to `any`"},
		{"box slice", `package main
func main() { panic([]int{1}) }`, "converting a value of IR type SliceType to `any`"},
		{"assert struct", `package main
type T struct{ X int }
func main() {
	r := recover()
	_ = r.(T)
}`, "type assertion on an `any` value to T is not supported yet"},
		{"switch slice", `package main
func main() {
	r := recover()
	switch r.(type) {
	case []int:
	}
}`, "type assertion on an `any` value to SliceType"},
		{"comma-ok blank ok", `package main
func main() {
	r := recover()
	v, _ := r.(int)
	_ = v
}`, "`v, _ := x.(T)` on an `any`"},
		{"comma-ok struct", `package main
type T struct{ X int }
func main() {
	r := recover()
	v, ok := r.(T)
	_, _ = v, ok
}`, "type assertion on an `any` value to T"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := goToAda(t, tc.src)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

// IR built without type information carries no Convert; the emitter
// boxes operands of a statically known type and rejects the rest.
func TestAnyOperandWithoutTypeInfo(t *testing.T) {
	t.Parallel()
	rec := &ir.BuiltinCall{Name: "recover"}
	pkg := wrapPkg(&ir.Function{Name: "f", Params: []*ir.Param{{Name: "s", Type: &ir.StringType{}}},
		Body: []ir.Stmt{
			&ir.If{Cond: &ir.BinOp{Op: "==", X: idn("s"), Y: rec}, Then: []ir.Stmt{
				&ir.BuiltinCall{Name: "panic", Args: []ir.Expr{idn("s")}},
			}},
		}})
	out, err := PackageFiles(pkg)
	if err != nil {
		t.Fatal(err)
	}
	wantInOrder(t, out["main.adb"],
		`Gada.Std.Any_Values."=" (Gada.Std.Any_Values.To_Any (S), Panic_Of_Any.Recover (Gada_Recover_Token))`,
		"Panic_Of_Any.Do_Panic (Gada.Std.Any_Values.To_Any (S));")
	bad := wrapPkg(&ir.Function{Name: "f", Body: []ir.Stmt{
		&ir.BuiltinCall{Name: "panic", Args: []ir.Expr{idn("unknown")}},
	}})
	if _, err := PackageFiles(bad); err == nil || !strings.Contains(err.Error(), "converted to `any` is unknown") {
		t.Fatalf("got %v", err)
	}
	if _, err := PackageFiles(wrapPkg(&ir.Function{Name: "f", Body: []ir.Stmt{
		&ir.BuiltinCall{Name: "panic"},
	}})); err == nil || !strings.Contains(err.Error(), "panic takes exactly 1 arg") {
		t.Fatalf("got %v", err)
	}
	e := newEmitter("p", &ir.File{})
	if got := e.emitAnyConvert(&ir.Convert{X: idn("x"), To: &ir.AnyType{}, From: &ir.AnyType{}}); got != "X" {
		t.Errorf("an `any` converts to itself, got %q", got)
	}
	e.emitAnyConvert(&ir.Convert{X: idn("x"), To: &ir.AnyType{}})
	if e.err == nil || !strings.Contains(e.err.Error(), "an unknown type") {
		t.Errorf("got %v", e.err)
	}
	e2 := newEmitter("p", &ir.File{})
	if _, err := e2.anyTargetFor(nil); err == nil {
		t.Error("a nil assertion target must be rejected")
	}
	if got := e2.emitRecoverExpr(); got != "Gada.Std.Any_Values.Nil_Value" {
		t.Errorf("recover() without the token is nil, got %q", got)
	}
	if e2.calleeRecovers(&ir.BuiltinCall{Name: "panic"}) {
		t.Error("a deferred builtin is not a recovering callee")
	}
	if e2.calleeRecovers(&ir.Call{Fun: &ir.Lit{Kind: ir.LitInt, Value: "1"}}) {
		t.Error("an unknown callee shape does not recover")
	}
}

// A method that calls recover() is armed when deferred through a
// selector.
func TestRecoverMethodArmed(t *testing.T) {
	t.Parallel()
	e := newEmitter("main", &ir.File{Decls: []ir.Decl{
		&ir.Function{Name: "Rescue", Receiver: &ir.Receiver{Name: "j", Type: "J"},
			Body: []ir.Stmt{&ir.ExprStmt{X: &ir.BuiltinCall{Name: "recover"}}}},
		&ir.Function{Name: "plain", Body: []ir.Stmt{&ir.BuiltinCall{Name: "recover"}}},
	}})
	e.collectRecoverFuncs()
	if !e.calleeRecovers(&ir.Call{Fun: &ir.Selector{X: idn("j"), Sel: "Rescue"}}) {
		t.Error("a recovering method is armed")
	}
	if !e.calleeRecovers(&ir.Call{Fun: idn("plain")}) {
		t.Error("a recovering function is armed")
	}
	if e.calleeRecovers(&ir.Call{Fun: idn("Rescue")}) {
		t.Error("a method name is not a function")
	}
}

// A panic frame with unnamed results remembers what a completed return
// set, so a deferred call that panics afterwards and is recovered leaves
// the returned values (conformance lang_panic_after_return).
func TestPanicFrameResultSlots(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
type P struct{ X int }
func rescue() { recover() }
func one() int { defer rescue(); return 3 }
func str() string { defer rescue(); return "k" }
func pair() (int, int) { defer rescue(); return 4, 5 }
func pt() P { defer rescue(); return P{X: 6} }
func er() error { defer rescue(); return nil }
func main() {
	a, b := pair()
	fmt.Println(one(), str(), a, b, pt().X, er() == nil)
}`)
	wantInOrder(t, out,
		"function One return Gada.Core.Ints.Int is",
		"Gada_Result : Gada.Core.Ints.Int := 0;",
		"Gada_Result := 3;",
		"return Gada_Result;",
		"return Gada_Result;",
		"function Str return String is",
		"Gada_Result : Ada.Strings.Unbounded.Unbounded_String;",
		`Gada_Result := Ada.Strings.Unbounded.To_Unbounded_String ("k");`,
		"return Ada.Strings.Unbounded.To_String (Gada_Result);",
		"procedure Pair",
		"Gada_Returned : Boolean := False;",
		"Gada_Returned := True;",
		"return;",
		"if not Gada_Returned then",
		"function Pt return P is",
		"Gada_Result : P := P'(X => 0);",
		"function Er return Gada.Std.Errors.Error_Access is",
		"Gada_Result : Gada.Std.Errors.Error_Access := null;")
}

// A `package main` with goroutines installs its panic instance as the
// scheduler's unhandled-exception handler, so a panic nothing recovers
// in a goroutine ends the program like Go (regression:
// lang_goroutine_panic, where the scheduler swallowed it). Without a
// panic instance the scheduler's own default (Gada.Core.Process.
// Unhandled) applies and nothing is installed.
func TestGoroutinePanicHandlerInstalled(t *testing.T) {
	t.Parallel()
	const set = "Gada.Async.Scheduler.Set_Unhandled_Handler (Panic_Of_Any.Goroutine_Exit'Unrestricted_Access);"
	mk := func(workerBody ...ir.Stmt) string {
		pkg := &ir.Package{Name: "main", Files: []*ir.File{
			{Name: "x.go", Decls: []ir.Decl{
				&ir.Function{Name: "worker", Body: workerBody},
				funcMain(&ir.GoStmt{Call: &ir.Call{Fun: idn("worker")}}),
			}},
		}}
		var buf bytes.Buffer
		if err := Package(pkg, &buf); err != nil {
			t.Fatalf("emit: %v", err)
		}
		return flattenSpaces(buf.String())
	}
	out := mk(&ir.BuiltinCall{Name: "panic", Args: []ir.Expr{litInt("3")}})
	init := strings.Index(out, "Gada.Async.Scheduler.Init;")
	at := strings.Index(out, set)
	if init < 0 || at < init {
		t.Errorf("panicking goroutine: want %q after Scheduler.Init in:\n%s", set, out)
	}
	if out := mk(); strings.Contains(out, "Set_Unhandled_Handler") {
		t.Errorf("panic-free program must not install a handler:\n%s", out)
	}
}

// `return v` in a panic frame with a single named result stores v in
// the result before returning, so the frame's handler returns it when a
// deferred call panics afterwards and is recovered (regression: the
// handler returned the named result's zero value; conformance
// lang_panic_after_return).
func TestPanicFrameNamedResultStored(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func rescue() { recover() }
func named() (n int) { defer rescue(); return 42 }
func main() { fmt.Println(named()) }`)
	wantInOrder(t, out,
		"function Named return Gada.Core.Ints.Int is",
		"N := 42;",
		"return N;",
		"Panic_Of_Any.Settle (E, Gada_Panic_Base, Gada_Defer_Panicked);",
		"return N;")
}

// A method named like one that calls recover() takes Go's recover token
// on entry even when it does not call recover() itself: a deferred
// `x.M()` arms the token by method name, and a helper the method calls
// must not find it armed (regression: conformance
// lang_recover_method_helper, where Beta.Handle's helper recovered).
func TestRecoverMethodNameTakesToken(t *testing.T) {
	t.Parallel()
	pkg := mustTranslate(t, `package main
import "fmt"
type H interface{ Handle(); Other() }
type A struct{ n int }
type B struct{ n int }
func (a A) Handle() { fmt.Println(recover()) }
func (a A) Other() {}
func helper() { fmt.Println(recover()) }
func (b B) Handle() { helper() }
func (b B) Other() { helper() }
func run(h H) { defer h.Handle(); h.Other(); panic("boom") }
func main() { run(A{1}); run(B{1}) }`)
	files, err := PackageFiles(pkg)
	if err != nil {
		t.Fatalf("emit: %v", err)
	}
	out := flattenSpaces(files["main_types.adb"])
	wantInOrder(t, out,
		"procedure Handle (B : ",
		"Gada_Recover_Token : constant Natural := Panic_Of_Any.Take_Recover_Token;",
		"pragma Unreferenced (Gada_Recover_Token);",
		"Helper;")
	other := out[strings.Index(out, "procedure Other (B : "):]
	other = other[:strings.Index(other, "end Other;")]
	if strings.Contains(other, "Take_Recover_Token") {
		t.Errorf("a method with another name takes no token:\n%s", other)
	}
}

// `r.(error)` and `case error:` on a recovered value name
// Gada.Std.Errors.Error_Access, so the file withs Gada.Std.Errors even
// when it never imports errors (regression: GNAT's `missing "with
// Gada.Std.Errors;"`; conformance lang_recover_error_assert).
func TestAnyErrorAssertWithsErrors(t *testing.T) {
	t.Parallel()
	for _, body := range []string{
		"_, ok := r.(error)\n\tif ok { fmt.Println(\"e\") }",
		"switch r.(type) {\n\tcase error:\n\t\tfmt.Println(\"e\")\n\t}",
	} {
		out := mustGoToAda(t, `package main
import "fmt"
func catch() {
	r := recover()
	`+body+`
}
func f() { defer catch(); panic(1) }
func main() { f() }`)
		wantInOrder(t, out, "with Gada.Std.Errors;", "procedure Catch is")
	}
}

// An armed deferred-call closure closes its arm level on the raise path
// too (Deferred_Raise, then Disarm_Recover), so the runtime's level
// count stays balanced and a nested frame's Disarm_Recover keeps an
// outer deferred call's recovered record (regression: the "[recovered]"
// line of Go's report chain was lost after a nested deferred call).
// An unarmed closure does not disarm.
func TestArmedClosureDisarmsOnRaise(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func quiet() { recover() }
func tidy() { defer quiet(); defer fmt.Println("t") }
func main() { defer tidy(); panic("first") }`)
	wantInOrder(t, out,
		"procedure Tidy is",
		"Panic_Of_Any.Arm_Recover (Gada_Panic_Base);",
		"Quiet;",
		"Panic_Of_Any.Disarm_Recover;",
		"Panic_Of_Any.Deferred_Raise (E, Gada_Panic_Base, Gada_Defer_Panicked);",
		"Panic_Of_Any.Disarm_Recover;",
		"raise;",
		"end Gada_Defer_Closure_1;")
	main := out[strings.Index(out, "end Tidy;"):]
	if strings.Contains(main, "Disarm_Recover") {
		t.Errorf("main's closure (Tidy does not recover) must not disarm:\n%s", main)
	}
}

// A `package main` with goroutines and deferred calls carries the panic
// instance even when it never says panic or recover: a goroutine's
// runtime error must count as a panic being unwound while its deferred
// calls run, so main cannot exit 0 first (regression: conformance
// lang_goroutine_runtime_error_wake). Without deferred calls, nothing
// can wake main mid-unwind and no instance is added.
func TestGoroutineDeferProgramGetsPanicInstance(t *testing.T) {
	t.Parallel()
	src := func(body string) string {
		return `package main
import "sync"
var wg sync.WaitGroup
func done() { wg.Done() }
func worker(n int) {
	` + body + `
	s := []int{1}
	_ = s[n]
}
func main() { wg.Add(1); go worker(3); wg.Wait() }`
	}
	out := mustGoToAda(t, src("defer done()"))
	wantInOrder(t, out,
		"package Panic_Of_Any is new Gada.Core.Panic",
		"Gada.Async.Scheduler.Set_Unhandled_Handler (Panic_Of_Any.Goroutine_Exit'Unrestricted_Access);")
	if out := mustGoToAda(t, src("done()")); strings.Contains(out, "Panic_Of_Any") {
		t.Errorf("no deferred calls: no panic instance:\n%s", out)
	}
}

// In a program without the panic protocol, a function or main with
// deferred calls ends Go's fatal error (Storage_Error: a stack
// overflow) before they run: its handler calls Gada.Core.Process.Fatal
// ahead of the Defer_Blocks' finalisation (regression: conformance
// lang_stack_overflow, where the deferred calls ran first).
func TestFatalHandlerBeforeDefers(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func f(n int) int { return f(n+1) + 1 }
func rec() { fmt.Println("deferred ran") }
func g() {
	defer rec()
	fmt.Println(f(0))
}
func main() { defer rec(); g() }`)
	wantInOrder(t, out,
		"procedure G is",
		"Gada_Defer_1 : Gada.Core.Defer.Defer_Block",
		"begin",
		"exception",
		"when E : Storage_Error =>",
		"Gada.Core.Process.Fatal (E);",
		"raise;",
		"end G;",
		"Gada_Defer_Armed_1 := True;",
		"when E : Storage_Error =>",
		"Gada.Core.Process.Fatal (E);",
		"end;",
		"Gada.Core.Process.Unhandled (E);")
}

// fmt.Println whose later operand can raise renders every operand to a
// string before printing any (Go evaluates them all first), so a panic
// leaves nothing half-printed (regression: conformance
// lang_println_eval_order printed "value " first). Operands that cannot
// raise keep the plain Print run.
func TestPrintlnEvaluatesOperandsFirst(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func show() { fmt.Println("rec:", recover()) }
func div(a, b int) {
	defer show()
	fmt.Println("value", a/b)
}
func main() { div(1, 0) }`)
	wantInOrder(t, out,
		"procedure Div",
		"declare",
		`Gada_Arg_1 : constant String := Gada.Core.IO.Image ("value");`,
		"Gada_Arg_2 : constant String := Gada.Core.IO.Image (A / B);",
		"begin",
		"Print (Gada_Arg_1);",
		`Print (" ");`,
		"Print (Gada_Arg_2);",
		"New_Line;",
		"end;")
	// show's operands cannot raise (recover() is an `any`).
	wantInOrder(t, out, "procedure Show is", `Print ("rec:");`,
		"Print (Gada.Std.Any_Values.Image (Panic_Of_Any.Recover (Gada_Recover_Token)));")
	anyOut := mustGoToAda(t, `package main
import "fmt"
func f() int { return 1 }
func main() {
	r := recover()
	fmt.Println(r, f())
}`)
	wantInOrder(t, anyOut,
		"Gada_Arg_1 : constant String := Gada.Std.Any_Values.Image (R);",
		"Gada_Arg_2 : constant String := Gada.Core.IO.Image (F);")
}

// err.Error() on a Go error value calls the dispatching Message
// primitive, and fmt.Println prints an error through
// Gada.Std.Errors.Image ("<nil>" or its text), in both Println forms
// (regression: GNAT's 'no selector "Error"' and no Print overload for
// an error; conformance std_errors_New, lang_multi_ret_err).
func TestErrorMethodAndPrint(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import (
	"errors"
	"fmt"
)
var ErrX = errors.New("x")
func get() error { return ErrX }
func main() {
	e := errors.New("boom")
	fmt.Println(e.Error(), e)
	fmt.Println(ErrX, get())
}`)
	wantInOrder(t, out,
		"Print (Gada.Std.Errors.Message (E.all));",
		"Print (Gada.Std.Errors.Image (E));",
		// Get can raise: the operands render first.
		"Gada_Arg_1 : constant String := Gada.Std.Errors.Image (ErrX);",
		"Gada_Arg_2 : constant String := Gada.Std.Errors.Image (Get);")
	plain := mustGoToAda(t, `package main
import (
	"errors"
	"fmt"
)
func main() {
	e := errors.New("boom")
	fmt.Println(e)
}`)
	wantInOrder(t, plain, "Print (Gada.Std.Errors.Image (E));")
}
