package emit

import (
	"strings"
	"testing"

	"github.com/gada-lang/gada/compiler/internal/ir"
)

// Tests for multi.go: user multi-value functions, named results, the
// blank identifier and multi-value forwarding (roadmap Phase 9, "User
// multi-value returns, named results, blank identifiers").

func TestMultiResultLowersToOutParamProcedure(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "errors"
func div(a, b int) (int, error) {
	if b == 0 {
		return 0, errors.New("div0")
	}
	return a / b, nil
}
func noArgs() (int, string) { return 1, "x" }
func main() {
	q, err := div(4, 2)
	if err == nil {
		println(q)
	}
	n, s := noArgs()
	_, _ = n, s
}`)
	wantInOrder(t, out,
		"procedure Div (A : Gada.Core.Ints.Int; B : Gada.Core.Ints.Int; Gada_Result_1 : out Gada.Core.Ints.Int; Gada_Result_2 : out Gada.Std.Errors.Error_Access) is",
		"begin",
		"Gada_Result_1 := 0;",
		"Gada_Result_2 := null;",
		"if B = 0 then",
		"Gada_Result_1 := 0;",
		`Gada_Result_2 := Gada.Std.Errors.New_K ("div0");`,
		"return;",
		"Gada_Result_1 := A / B;",
		"Gada_Result_2 := null;",
		"return;",
		"end Div;",
		"procedure NoArgs (Gada_Result_1 : out Gada.Core.Ints.Int; Gada_Result_2 : out Ada.Strings.Unbounded.Unbounded_String) is",
		`Gada_Result_2 := Ada.Strings.Unbounded.To_Unbounded_String ("x");`,
		"Q : Gada.Core.Ints.Int;",
		"Err : Gada.Std.Errors.Error_Access;",
		"Div (4, 2, Q, Err);",
		"NoArgs (N, S);")
}

func TestNamedResultsBareReturnAndSwapTemps(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
func swapped() (a, b int) {
	a = 1
	b = 2
	return b, a
}
func split(sum int) (x, y int) {
	x = sum / 2
	y = sum - x
	return
}
func main() {
	p, q := swapped()
	r, s := split(9)
	_, _, _, _ = p, q, r, s
}`)
	wantInOrder(t, out,
		"procedure Swapped (A : out Gada.Core.Ints.Int; B : out Gada.Core.Ints.Int) is",
		"A := 0;", "B := 0;", "A := 1;", "B := 2;",
		"declare",
		"Gada_Ret_1 : constant Gada.Core.Ints.Int := B;",
		"Gada_Ret_2 : constant Gada.Core.Ints.Int := A;",
		"begin",
		"A := Gada_Ret_1;",
		"B := Gada_Ret_2;",
		"end;",
		"return;",
		"procedure Split (Sum : Gada.Core.Ints.Int; X : out Gada.Core.Ints.Int; Y : out Gada.Core.Ints.Int) is",
		"X := Sum / 2;",
		"Y := Sum - X;",
		"return;",
		"end Split;")
}

func TestNamedSingleResultIsALocal(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func single() (n int) {
	n = 5
	return
}
func named() (s string) {
	s = "x"
	return
}
func boom() (n int) {
	n = 3
	if n > 5 {
		panic(1)
	}
	return
}
func main() {
	fmt.Println(single(), named(), boom())
}`)
	wantInOrder(t, out,
		"function Single return Gada.Core.Ints.Int is",
		"N : Gada.Core.Ints.Int := 0;",
		"N := 5;",
		"return N;",
		"function Named return String is",
		"S : Ada.Strings.Unbounded.Unbounded_String := Ada.Strings.Unbounded.Null_Unbounded_String;",
		`S := Ada.Strings.Unbounded.To_Unbounded_String ("x");`,
		"return Ada.Strings.Unbounded.To_String (S);",
		"function Boom return Gada.Core.Ints.Int is",
		"N : Gada.Core.Ints.Int := 0;",
		"exception",
		// A recovered panic returns the named result's current value.
		"return N;",
		"end Boom;")
}

func TestMultiValueCallSites(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func pair() (int, int) { return 1, 2 }
func trio() (int, string, bool) { return 1, "a", true }
func main() {
	a, b := pair()
	_, c := pair()
	a, b = pair()
	_, b = pair()
	xs := []int{0}
	xs[0], a = pair()
	pair()
	n, s, ok := trio()
	_, _, _, _, _ = a, b, c, n, ok
	fmt.Println(s)
}`)
	wantInOrder(t, out,
		"A : Gada.Core.Ints.Int;",
		"B : Gada.Core.Ints.Int;",
		"Gada_Discard_1 : Gada.Core.Ints.Int;",
		"C : Gada.Core.Ints.Int;",
		"begin",
		"Pair (A, B);",
		"Pair (Gada_Discard_1, C);",
		"Pair (A, B);",
		// `_, b = pair()`: the blank gets a block-local temp.
		"declare", "Gada_Out_2 : Gada.Core.Ints.Int;", "begin", "Pair (Gada_Out_2, B);", "end;",
		// `xs[0], a = pair()`: an out actual must be a variable.
		"declare", "Gada_Out_3 : Gada.Core.Ints.Int;", "begin", "Pair (Gada_Out_3, A);",
		"Slices_Of_Int.Set_Element (Xs, 0 + 1, Gada_Out_3);", "end;",
		// A discarded multi-value call.
		"declare", "Gada_Out_4 : Gada.Core.Ints.Int;", "Gada_Out_5 : Gada.Core.Ints.Int;", "begin", "Pair (Gada_Out_4, Gada_Out_5);", "end;",
		"S : Ada.Strings.Unbounded.Unbounded_String := Ada.Strings.Unbounded.To_Unbounded_String (\"\");",
		"Trio (N, S, Ok);")
	// `_, …, _ = idents` has nothing to evaluate.
	if strings.Contains(out, "Gada_Par_") {
		t.Errorf("blank targets of identifiers need no temps:\n%s", out)
	}
}

func TestRedeclaredDefineWritesExistingVariable(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "errors"
func parse(s string) (int, error) { return 0, errors.New(s) }
func f() (err error) {
	n, err := parse("x")
	m := n + 1
	if m == 1 {
		return
	}
	return nil
}
func main() { _ = f() }`)
	wantInOrder(t, out,
		"function F return Gada.Std.Errors.Error_Access is",
		"Err : Gada.Std.Errors.Error_Access := null;",
		"N : Gada.Core.Ints.Int;",
		"M : Gada.Core.Ints.Int;",
		"begin",
		`Parse ("x", N, Err);`,
		"M := N + 1;",
		"return Err;")
	if strings.Count(out, "Err : Gada.Std.Errors.Error_Access") != 1 {
		t.Errorf("redeclared err must not get a second declaration:\n%s", out)
	}
}

func TestForwardingMultiValueCalls(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func pair(a, b int) (int, int) { return a + 1, b + 1 }
func add(a, b int) int { return a + b }
func both() (int, int) { return pair(1, 2) }
func sum() int { return add(pair(3, 4)) }
func main() {
	fmt.Println(pair(pair(1, 2)))
	x := add(pair(5, 6)) * 2
	if add(pair(0, 0)) > 1 {
		x = 0
	} else if add(pair(9, 9)) > 1 {
		x = 1
	}
	if y := add(pair(7, 7)); y > x {
		fmt.Println(y)
	}
	fmt.Println(x, both, sum())
}`)
	wantInOrder(t, out,
		// `return pair(1, 2)` writes straight into the out parameters.
		"procedure Both (Gada_Result_1 : out Gada.Core.Ints.Int; Gada_Result_2 : out Gada.Core.Ints.Int) is",
		"Pair (1, 2, Gada_Result_1, Gada_Result_2);",
		"return;",
		"function Sum return Gada.Core.Ints.Int is",
		"declare", "Gada_Fwd_1 : Gada.Core.Ints.Int;", "Gada_Fwd_2 : Gada.Core.Ints.Int;", "begin",
		"Pair (3, 4, Gada_Fwd_1, Gada_Fwd_2);",
		"return Add (Gada_Fwd_1, Gada_Fwd_2);",
		"end;",
		// Nested forwards run innermost first; Println expands the temps.
		"Pair (1, 2, Gada_Fwd_3, Gada_Fwd_4);",
		"Pair (Gada_Fwd_3, Gada_Fwd_4, Gada_Fwd_5, Gada_Fwd_6);",
		"Print (Gada_Fwd_5);", `Print (" ");`, "Print (Gada_Fwd_6);",
		// A define forwarding a call: the temps wrap the define's block.
		"Pair (5, 6, Gada_Fwd_7, Gada_Fwd_8);",
		"declare", "X : Gada.Core.Ints.Int := Add (Gada_Fwd_7, Gada_Fwd_8) * 2;",
		"Pair (0, 0, Gada_Fwd_9, Gada_Fwd_10);",
		"if Add (Gada_Fwd_9, Gada_Fwd_10) > 1 then",
		// An else-if forwarding a call is not folded into elsif: its
		// call must run only when the first condition is false.
		"else",
		"Pair (9, 9, Gada_Fwd_11, Gada_Fwd_12);",
		"if Add (Gada_Fwd_11, Gada_Fwd_12) > 1 then",
		"Pair (7, 7, Gada_Fwd_13, Gada_Fwd_14);",
		"Y : Gada.Core.Ints.Int := Add (Gada_Fwd_13, Gada_Fwd_14);")
	if strings.Contains(out, "elsif") {
		t.Errorf("forwarding else-if must not fold into elsif:\n%s", out)
	}
}

func TestParallelAssignmentAndDefine(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func noisy(n int) int { return n }
func main() {
	x, y := 1, 2
	x, y = y, x
	_, z := noisy(8), 9
	s, t := "a", "b"
	s, t = t, s
	x, _ = y, noisy(1)
	fmt.Println(x, y, z, s, t)
}`)
	wantInOrder(t, out,
		"X : Gada.Core.Ints.Int := 1;",
		"Y : Gada.Core.Ints.Int := 2;",
		"begin",
		"declare",
		"Gada_Par_1 : Gada.Core.Ints.Int := Y;",
		"Gada_Par_2 : Gada.Core.Ints.Int := X;",
		"begin",
		"X := Gada_Par_1;",
		"Y := Gada_Par_2;",
		"end;",
		"Gada_Discard_3 : constant Gada.Core.Ints.Int := Noisy (8);",
		"pragma Unreferenced (Gada_Discard_3);",
		"Z : Gada.Core.Ints.Int := 9;",
		"Gada_Par_4 : Ada.Strings.Unbounded.Unbounded_String := Ada.Strings.Unbounded.To_Unbounded_String (Ada.Strings.Unbounded.To_String (T));",
		"S := Ada.Strings.Unbounded.To_Unbounded_String (Ada.Strings.Unbounded.To_String (Gada_Par_4));",
		// `x, _ = y, noisy(1)` still evaluates noisy(1).
		"Gada_Par_6 : Gada.Core.Ints.Int := Y;",
		"Gada_Par_7 : Gada.Core.Ints.Int := Noisy (1);",
		"X := Gada_Par_6;")
}

func TestBlankParametersGetNames(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
func f(_ int, b int, _ string) int { return b }
func main() { _ = f(1, 2, "x") }`)
	wantInOrder(t, out,
		"function F (Gada_Param_1 : Gada.Core.Ints.Int; B : Gada.Core.Ints.Int; Gada_Param_3 : String) return Gada.Core.Ints.Int is")
}

func TestMultiValueRejections(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, src, want string }{
		{"forward in loop condition", `package main
func pair() (int, int) { return 1, 2 }
func add(a, b int) int { return a + b }
func main() {
	for i := 0; i < add(pair()); i++ {
	}
}`, "multi-value call is usable only"},
		{"parallel redeclaring define", `package main
func main() {
	x := 1
	if true {
		_ = x
	}
	x, y := 2, x
	_ = y
}`, "parallel := that re-assigns"},
	} {
		c := c
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			_, err := goToAda(t, c.src)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want error containing %q", err, c.want)
			}
		})
	}
}

// TestMultiValueIRRejections drives the shapes the Go type checker
// never produces (or that need *types.Info the IR lacks) straight
// through the emitter.
func TestMultiValueIRRejections(t *testing.T) {
	t.Parallel()
	two := []*ir.Param{{Type: &ir.IntType{}}, {Type: &ir.IntType{}}}
	pairCall := func(rts ...ir.Type) *ir.Call {
		return &ir.Call{Fun: idn("pair"), ResultTypes: rts}
	}
	pair := &ir.Function{Name: "pair", Results: two,
		Body: []ir.Stmt{&ir.Return{Results: []ir.Expr{litInt("1"), litInt("2")}}}}
	withMain := func(body ...ir.Stmt) *ir.Package {
		return wrapPkg(pair, funcMain(body...))
	}
	for _, c := range []struct {
		name string
		pkg  *ir.Package
		want string
	}{
		{"return operand count", wrapPkg(&ir.Function{Name: "two", Results: two,
			Body: []ir.Stmt{&ir.Return{Results: []ir.Expr{litInt("1"), litInt("2"), litInt("3")}}}}),
			"3 operands for 2 results"},
		{"unsupported result type", wrapPkg(&ir.Function{Name: "two",
			Results: []*ir.Param{{Type: &ir.IntType{}}, {Type: &ir.NamedType{Name: "Nope"}}},
			Body:    []ir.Stmt{&ir.Return{}}}),
			`type "Nope"`},
		{"named temp type", wrapPkg(&ir.Function{Name: "two",
			Results: []*ir.Param{{Name: "a", Type: &ir.IntType{}}, {Name: "b", Type: &ir.NamedType{Name: "Nope"}}},
			Body:    []ir.Stmt{&ir.Return{Results: []ir.Expr{litInt("1"), litInt("2")}}}}),
			`type "Nope"`},
		{"discarded call unknown type", withMain(pairCall(&ir.IntType{}, nil)),
			"discarded multi-value call: unknown result type"},
		{"assign unknown type", withMain(&ir.Assign{
			LHS: []ir.Expr{idn("_"), idn("_")}, RHS: []ir.Expr{pairCall(nil, &ir.IntType{})}}),
			"multi-value assignment: unknown result type"},
		{"forward unknown type", withMain(&ir.Call{Fun: idn("pair"),
			Args: []ir.Expr{pairCall(&ir.IntType{}, nil)}}),
			"forwarded multi-value call: unknown result type"},
		{"parallel unknown type", withMain(&ir.Assign{
			LHS: []ir.Expr{idn("p"), idn("q")},
			RHS: []ir.Expr{idn("x"), idn("y")}}),
			"parallel assignment: the type of operand 1 is unknown"},
		{"blank decl unknown type", withMain(&ir.Assign{Define: true,
			LHS: []ir.Expr{idn("_"), idn("y")},
			RHS: []ir.Expr{&ir.Call{Fun: idn("g")}, litInt("1")}}),
			"`_` target: the type of its operand is unknown"},
	} {
		c := c
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			_, err := PackageFiles(c.pkg)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want error containing %q", err, c.want)
			}
		})
	}
}

// TestNamedResultsOfCompositeTypesAreZeroed is the regression for named
// results of struct/slice/map/chan type starting with garbage, the
// caller's value (copy-in) or an alias of an argument
// (review-tranche1, blocker).
func TestNamedResultsOfCompositeTypesAreZeroed(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
type Pt struct{ X, Y int }
func f(k int) (q Pt, s []int, m map[int]int, c chan int, ok bool) {
	if k > 0 {
		q.X = k
	}
	return
}
func one() (q Pt) {
	q.X = 1
	return
}
func main() {
	a, s, m, c, ok := f(0)
	_, _, _, _, _ = a, s, m, c, ok
	var z Pt
	_ = z
	_ = one()
}`)
	wantInOrder(t, out,
		"procedure F (K : Gada.Core.Ints.Int; Q : out Pt;",
		"Q := Pt'(X => 0, Y => 0);",
		"S := Slices_Of_Int.Empty;",
		"M := Maps_Of_Int_To_Int.Make_Map (0);",
		"C := Channels_Of_Int.No_Channel;",
		"Ok := False;",
		"function One return Pt is",
		"Q : Pt := Pt'(X => 0, Y => 0);",
		"Z : Pt := Pt'(X => 0, Y => 0);")
}

// TestOutActualsThatCouldAliasGoThroughTemps: `v, ok = f(v)` with v a
// record would pass v both as the in argument and the (by-reference)
// out actual; the callee zeroes its result on entry and clobbers its
// own argument. Such targets, package variables, and our own results
// forwarded by `return f(q)` receive the value through a temp.
func TestOutActualsThatCouldAliasGoThroughTemps(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
type Pt struct{ X, Y int }
var g Pt
func sw(p Pt) (q Pt, ok int) {
	q.X = p.Y
	ok = 1
	return
}
func fwd(p Pt) (q Pt, n int) {
	return sw(q)
}
func main() {
	v := Pt{X: 1}
	ok := 0
	v, ok = sw(v)
	w, ok := sw(v)
	g, ok = sw(w)
	println(v.X, w.X, ok)
}`)
	wantInOrder(t, out,
		"procedure Fwd",
		"Sw (Q, Gada_Out_1, Gada_Out_2);",
		"Q := Gada_Out_1;",
		"N := Gada_Out_2;",
		"Sw (V, Gada_Out_3, Ok);",
		"V := Gada_Out_3;",
		"Sw (W, Gada_Out_4, Ok);",
		"G := Gada_Out_4;")
}

// TestTupleAssignCapturesIndexOperands: Go evaluates the index operands
// of the targets before any store (`i, a[i] = 1, 9` writes the old
// a[i]); both the tuple and the multi-value call form capture them.
func TestTupleAssignCapturesIndexOperands(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
func two() (int, int) { return 1, 9 }
func main() {
	a := []int{0, 0, 0}
	m := map[int]int{}
	i := 0
	i, a[i] = two()
	i, a[i], m[i] = 0, 5, 6
	println(i, a[0], m[0])
}`)
	wantInOrder(t, out,
		"Gada_Idx_1 : Gada.Core.Ints.Int := I;",
		"Two (I, Gada_Out_2);",
		"Slices_Of_Int.Set_Element (A, Integer (Gada_Idx_1) + 1, Gada_Out_2);",
		"Gada_Idx_3 : Gada.Core.Ints.Int := I;",
		"Gada_Idx_4 : Gada.Core.Ints.Int := I;",
		"I := Gada_Par_5;",
		"Integer (Gada_Idx_3) + 1",
		"Gada_Idx_4")
}

// TestTupleAssignCapturesFieldAndElementReads: an index operand that
// reads a field or element another target of the same statement stores
// into is evaluated before any store (`p.X, ps[p.X] = 1, 7` writes the
// old ps[p.X]), on both the tuple and the multi-value call path.
func TestTupleAssignCapturesFieldAndElementReads(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
type Pt struct{ X, Y int }
func two() (int, int) { return 1, 5 }
func main() {
	p := Pt{0, 1}
	ps := []int{0, 0}
	p.X, ps[p.X] = 1, 7
	a := []int{0, 0}
	a[0], a[a[0]] = two()
	println(p.X, ps[0], a[0])
}`)
	wantInOrder(t, out,
		"Gada_Idx_1 : Gada.Core.Ints.Int := P.X;",
		"P.X := Gada_Par_2;",
		"Slices_Of_Int.Set_Element (Ps, Integer (Gada_Idx_1) + 1, Gada_Par_3);",
		"Gada_Idx_4 : Gada.Core.Ints.Int := Slices_Of_Int.Element (A, 0 + 1);",
		"Two (Gada_Out_5, Gada_Out_6);",
		"Integer (Gada_Idx_4) + 1, Gada_Out_6")
}

// TestTupleAssignRejectsUntypedUnstableIndex: an index operand that a
// store of the same statement may change, on a container whose type the
// emitter cannot name, is rejected rather than read after the store.
func TestTupleAssignRejectsUntypedUnstableIndex(t *testing.T) {
	t.Parallel()
	_, err := goToAda(t, `package main
var g = []int{0, 0}
func f() []int { return g }
func main() {
	i := 0
	i, f()[i] = 1, 2
	println(i)
}`)
	if err == nil || !strings.Contains(err.Error(), "cannot type the index operand") {
		t.Fatalf("got %v", err)
	}
}

func TestTupleAssignRejectsReassignedContainer(t *testing.T) {
	t.Parallel()
	_, err := goToAda(t, `package main
func main() {
	a := []int{1}
	b := []int{2}
	a, a[0] = b, 3
	println(a[0])
}`)
	if err == nil || !strings.Contains(err.Error(), "both re-assigns a and stores into an element") {
		t.Fatalf("got %v", err)
	}
}

func TestNamedResultWithoutZeroIsRejected(t *testing.T) {
	t.Parallel()
	_, err := goToAda(t, `package main
type I interface{ M() int }
func two() (a int, b I) { return }
func main() {
	x, _ := two()
	println(x)
}`)
	if err == nil || !strings.Contains(err.Error(), `named result "b" of two`) {
		t.Fatalf("got %v", err)
	}
}
