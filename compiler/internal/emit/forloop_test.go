package emit

import (
	"strings"
	"testing"

	"github.com/gada-lang/gada/compiler/internal/ir"
)

// A counting loop whose bound is a literal, an unwritten local, or len
// of an unwritten slice keeps the Ada for-loop fast path.
func TestForFastPathStableBounds(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
func main() {
	n := 4
	s := []int{1, 2}
	t := 0
	for i := 0; i < 3; i++ {
		t += i
	}
	for i := 0; i < n-1; i++ {
		t += i
	}
	for i := 0; i < len(s); i++ {
		s[i] = t
	}
	_ = t
}`)
	wantInOrder(t, out,
		"for I in Gada.Core.Ints.Int range 0 .. 3 - 1 loop",
		"for I in Gada.Core.Ints.Int range 0 .. (N - 1) - 1 loop",
		"for I in Gada.Core.Ints.Int range 0 ..")
	if strings.Contains(out, "exit") {
		t.Fatalf("a stable counting loop took the general lowering:\n%s", out)
	}
}

// Every shape whose condition may change while the body runs, or whose
// loop variable the body writes, re-evaluates the condition each
// iteration (Go semantics) instead of an Ada for loop.
func TestForGeneralLoweringWhenBoundMayChange(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, src string }{
		{"bound assigned", `package main
func main() {
	n := 3
	for i := 0; i < n; i++ {
		n = 6
	}
}`},
		{"bound is a call", `package main
func lim() int { return 3 }
func main() {
	for i := 0; i < lim(); i++ {
	}
}`},
		{"bound is a package var", `package main
var lim = 3
func main() {
	for i := 0; i < lim; i++ {
	}
}`},
		{"loop var assigned", `package main
func main() {
	for i := 0; i < 10; i++ {
		i += 2
	}
}`},
		{"bound redeclared in a nested range", `package main
func main() {
	n := 3
	for i := 0; i < n; i++ {
		for n = range 2 {
		}
	}
}`},
		{"len of an appended slice", `package main
func main() {
	s := []int{1}
	for i := 0; i < len(s); i++ {
		if i < 3 {
			s = append(s, i)
		}
	}
}`},
		{"len of a map", `package main
func main() {
	m := map[int]int{1: 1}
	for i := 0; i < len(m); i++ {
	}
}`},
		{"bound read through a field", `package main
type P struct{ N int }
func main() {
	p := P{N: 2}
	for i := 0; i < p.N; i++ {
	}
}`},
		{"less-or-equal", `package main
func main() {
	for i := 0; i <= 3; i++ {
	}
}`},
	} {
		c := c
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			out := mustGoToAda(t, c.src)
			wantInOrder(t, out, "I : Gada.Core.Ints.Int := 0;", "loop",
				"if not (I", "exit", "end if;", "I := I + 1;", "end loop")
			if strings.Contains(out, "for I in") {
				t.Fatalf("took the Ada for-loop fast path:\n%s", out)
			}
		})
	}
}

// The general lowering places `continue` before the post statement and
// runs a forwarded multi-value call in the condition every iteration.
func TestForGeneralContinueAndForwardedCond(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
func pair() (int, int) { return 1, 2 }
func add(a, b int) int { return a + b }
func main() {
	s := 0
	for i := 0; i < add(pair()); i++ {
		if i == 1 {
			continue
		}
		s += i
	}
	_ = s
}`)
	wantInOrder(t, out,
		"Gada_Loop_1 : loop",
		"Pair (Gada_Fwd_1, Gada_Fwd_2);",
		"if not (I < Add (Gada_Fwd_1, Gada_Fwd_2)) then",
		"exit Gada_Loop_1;",
		"goto Gada_Continue_1;",
		"S := S + I;",
		"<<Gada_Continue_1>>",
		"I := I + 1;",
		"end loop Gada_Loop_1;")
}

// A for loop without a define in its init, or without a condition,
// still lowers through the general shape.
func TestForGeneralPlainInitAndNoCond(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
func main() {
	i := 0
	for i = 5; i > 0; i-- {
	}
	for ; ; i++ {
		if i > 9 {
			break
		}
	}
}`)
	wantInOrder(t, out,
		"I := 5;", "loop", "if not (I > 0) then", "I := I - 1;", "end loop",
		"loop", "if I > 9 then", "I := I + 1;", "end loop")
}

func TestWrittenNames(t *testing.T) {
	t.Parallel()
	id := func(n string) *ir.Ident { return &ir.Ident{Name: n} }
	one := &ir.Lit{Kind: ir.LitInt, Value: "1"}
	body := []ir.Stmt{
		&ir.Assign{LHS: []ir.Expr{id("a")}, RHS: []ir.Expr{one}},
		&ir.Assign{LHS: []ir.Expr{&ir.Selector{X: id("st"), Sel: "F"}}, RHS: []ir.Expr{one}},
		&ir.Assign{LHS: []ir.Expr{&ir.UnaryOp{Op: "*", X: id("pp")}}, RHS: []ir.Expr{one}},
		&ir.Assign{LHS: []ir.Expr{&ir.IndexExpr{X: id("sl"), Index: one}}, RHS: []ir.Expr{one}},
		&ir.If{
			Init: &ir.Assign{Define: true, LHS: []ir.Expr{id("d")}, RHS: []ir.Expr{one}},
			Cond: id("c"),
			Then: []ir.Stmt{&ir.ExprStmt{X: &ir.UnaryOp{Op: "&", X: id("addr")}}},
			Else: []ir.Stmt{&ir.Return{Results: []ir.Expr{&ir.UnaryOp{Op: "&", X: id("ret")}}}},
		},
		&ir.For{
			Init: &ir.Assign{Define: true, LHS: []ir.Expr{id("fi")}, RHS: []ir.Expr{one}},
			Cond: id("c"),
			Post: &ir.Assign{LHS: []ir.Expr{id("fp")}, RHS: []ir.Expr{one}},
			Body: []ir.Stmt{&ir.Call{Fun: &ir.Selector{X: id("recv"), Sel: "M"}}},
		},
		&ir.RangeStmt{KeyName: "k", ValueName: "v", X: id("xs")},
		&ir.BuiltinCall{Name: "append", Args: []ir.Expr{&ir.UnaryOp{Op: "&", X: id("bi")}}},
		&ir.DeferStmt{Call: &ir.Call{Fun: id("f"), Args: []ir.Expr{&ir.UnaryOp{Op: "&", X: id("df")}}}},
		&ir.GoStmt{Call: &ir.Call{Fun: id("f"), Args: []ir.Expr{&ir.UnaryOp{Op: "&", X: id("gs")}}}},
		&ir.ChanSend{Chan: id("ch"), Value: &ir.UnaryOp{Op: "&", X: id("cs")}},
		&ir.SelectStmt{Cases: []*ir.SelectCase{
			{Kind: ir.SelectCaseRecv, Chan: id("ch"), ValueLHS: "sv", OKLHS: "sok",
				Body: []ir.Stmt{&ir.Assign{LHS: []ir.Expr{id("sb")}, RHS: []ir.Expr{one}}}},
			{Kind: ir.SelectCaseDefault},
		}},
		&ir.TypeSwitch{X: id("x"), Var: "tv", Cases: []*ir.TypeSwitchCase{
			{Body: []ir.Stmt{&ir.Assign{LHS: []ir.Expr{id("tb")}, RHS: []ir.Expr{one}}}},
		}},
		&ir.Branch{Tok: "break"},
	}
	got := writtenNames(body)
	for _, n := range []string{"a", "st", "pp", "d", "addr", "ret", "fi", "fp",
		"recv", "k", "v", "bi", "df", "gs", "cs", "sv", "sok", "sb", "tv", "tb"} {
		if !got[n] {
			t.Errorf("%s not reported written", n)
		}
	}
	for _, n := range []string{"sl", "c", "xs", "ch", "x", "f", ""} {
		if got[n] {
			t.Errorf("%q reported written", n)
		}
	}
}

func TestStableBound(t *testing.T) {
	t.Parallel()
	e := newEmitter("main", &ir.File{})
	e.localTypes = map[string]ir.Type{
		"n": &ir.IntType{}, "s": &ir.SliceType{Elem: &ir.IntType{}},
		"str": &ir.StringType{}, "m": &ir.MapType{Key: &ir.IntType{}, Value: &ir.IntType{}},
		"g": &ir.IntType{}, "w": &ir.IntType{},
	}
	e.globalTypes = map[string]ir.Type{"g": &ir.IntType{}}
	written := map[string]bool{"w": true}
	id := func(n string) *ir.Ident { return &ir.Ident{Name: n} }
	one := &ir.Lit{Kind: ir.LitInt, Value: "1"}
	lenOf := func(x ir.Expr) ir.Expr { return &ir.BuiltinCall{Name: "len", Args: []ir.Expr{x}} }
	for _, c := range []struct {
		x    ir.Expr
		want bool
	}{
		{one, true},
		{id("n"), true},
		{id("w"), false},
		{id("g"), false},
		{id("undeclared"), false},
		{&ir.UnaryOp{Op: "-", X: id("n")}, true},
		{&ir.UnaryOp{Op: "!", X: id("n")}, false},
		{&ir.BinOp{Op: "*", X: id("n"), Y: one}, true},
		{&ir.BinOp{Op: "+", X: id("n"), Y: id("w")}, false},
		{&ir.BinOp{Op: "==", X: id("n"), Y: one}, false},
		{&ir.Convert{X: id("n"), To: &ir.IntType{Kind: "int64"}}, true},
		{lenOf(id("s")), true},
		{lenOf(id("str")), true},
		{lenOf(id("m")), false},
		{lenOf(id("w")), false},
		{lenOf(&ir.Selector{X: id("s"), Sel: "X"}), false},
		{&ir.BuiltinCall{Name: "cap", Args: []ir.Expr{id("s")}}, false},
		{&ir.Call{Fun: id("f")}, false},
	} {
		if got := e.stableBound(c.x, written); got != c.want {
			t.Errorf("stableBound(%#v) = %v, want %v", c.x, got, c.want)
		}
	}
}
