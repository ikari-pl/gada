package translate

import (
	"go/ast"
	"strings"
	"testing"

	"github.com/gada-lang/gada/compiler/internal/ir"
)

// Function literals (closure.go; roadmap/09-language-completeness.md,
// closures item, "Non-escaping function literals as nested
// subprograms"; conformance lang_closure_capture,
// lang_defer_recover_closure, lang_defer_named_result).

// The three non-escaping forms become *ir.FuncLit: a deferred literal
// and an immediate call get hidden names, a bound literal the local's
// name, and calls through the local point at the literal.
func TestFuncLitNonEscapingForms(t *testing.T) {
	t.Parallel()
	file := typedFile(t, `package p
func f(p int) (r int) {
	n := 0
	inc := func(k int) { n += k + p }
	var twice = func() { inc(1); (inc)(2) }
	twice()
	defer func() { r = n }()
	defer (func(x int) { n = x })(3)
	return (func() int { return 1 })()
}`)
	body := funcBody(t, file)
	inc := body[1].(*ir.Assign).RHS[0].(*ir.FuncLit)
	if inc.Name != "inc" || len(inc.Params) != 1 || inc.Params[0].Name != "k" {
		t.Fatalf("bound literal = %+v", inc)
	}
	twice := body[2].(*ir.Assign).RHS[0].(*ir.FuncLit)
	if twice.Name != "twice" {
		t.Fatalf("var-bound literal name = %q", twice.Name)
	}
	for i, s := range twice.Body {
		if c := s.(*ir.Call); c.Lit != inc {
			t.Errorf("call %d through inc: Lit = %v, want the bound literal", i, c.Lit)
		}
	}
	if c := body[3].(*ir.Call); c.Lit != twice {
		t.Errorf("twice(): Lit = %v", c.Lit)
	}
	d1 := body[4].(*ir.DeferStmt)
	if fl := d1.Call.(*ir.Call).Fun.(*ir.FuncLit); fl.Name != ir.FuncLitName(1) {
		t.Errorf("deferred literal name = %q", fl.Name)
	}
	// r is a result and p a parameter: always visible; n is a local.
	if got := strings.Join(d1.Locals, ","); got != "n" {
		t.Errorf("deferred literal Locals = %q, want n", got)
	}
	d2 := body[5].(*ir.DeferStmt)
	if fl := d2.Call.(*ir.Call).Fun.(*ir.FuncLit); fl.Name != ir.FuncLitName(2) {
		t.Errorf("parenthesised deferred literal name = %q", fl.Name)
	}
	ret := body[6].(*ir.Return).Results[0].(*ir.Call)
	if fl := ret.Fun.(*ir.FuncLit); fl.Name != ir.FuncLitName(3) || len(fl.Results) != 1 {
		t.Errorf("immediate literal = %+v", fl)
	}
}

// `defer h()` through a bound local lists h; a literal's own locals and
// a nested literal's reads of the outer function's variables count only
// where they are declared.
func TestFuncLitDeferLocals(t *testing.T) {
	t.Parallel()
	file := typedFile(t, `package p
func f() {
	n := 0
	h := func() { n++ }
	defer h()
	func() {
		m := 1
		defer func() {
			k := 2
			_ = k + m + n
		}()
	}()
}`)
	body := funcBody(t, file)
	if got := strings.Join(body[2].(*ir.DeferStmt).Locals, ","); got != "h" {
		t.Errorf("defer h(): Locals = %q, want h", got)
	}
	inner := body[3].(*ir.Call).Fun.(*ir.FuncLit)
	if got := strings.Join(inner.Body[1].(*ir.DeferStmt).Locals, ","); got != "m" {
		t.Errorf("nested deferred literal: Locals = %q, want m", got)
	}
}

// Every other literal escapes and is rejected with a diagnostic that
// names it and points at the escaping-closures sub-item; so are the
// shapes the nested-subprogram lowering cannot express.
func TestFuncLitRejected(t *testing.T) {
	t.Parallel()
	const item = `sub-item "Escaping closures as GC-allocated closure objects"`
	for _, c := range []struct{ name, src, want string }{
		{"returned", `package p
func f() { func() { return }() ; g() }
type A interface{}
func g() A { return func() {} }`, "escapes: it is returned"},
		{"argument", `package p
type A interface{}
func g(x A) {}
func f() { g(func() {}) }`, "is passed as an argument"},
		{"go", `package p
func f() { go func() {}() }`, "is the operand of a go statement"},
		{"go bound", `package p
func f() { h := func() {}; go h() }`, "bound to `h`, which is the operand of a go statement"},
		{"reassigned", `package p
func f() { h := func() {}; h = nil; h() }`, "bound to `h`, which is reassigned"},
		{"used as value", `package p
func f() { h := func() {}; _ = h != nil }`, "bound to `h`, which is used as a value"},
		{"assigned", `package p
type A interface{}
func f() { var x A; x = func() {}; _ = x }`, "is assigned to a variable"},
		{"multi define", `package p
func f() { a, b := func() {}, 1; a(); _ = b }`, "is assigned to a variable"},
		{"blank", `package p
func f() { var _ = func() {} }`, "blank identifier"},
		{"composite", `package p
type A interface{}
func f() { _ = []A{func() {}} }`, "stored in a composite literal"},
		{"keyed composite", `package p
type A interface{}
func f() { _ = map[int]A{1: func() {}} }`, "stored in a composite literal"},
		{"sent", `package p
type A interface{}
func f(c chan A) { c <- func() {} }`, "sent on a channel"},
		{"comparison", `package p
func f() bool { return func() {} != nil }`, "is used as a value"},
		{"package level", `package p
var z = func() int { return 1 }()`, "outside a function body escapes"},
		{"self name", `package p
func g() {}
func f() { g := func() { g() }; g() }`, "refers to an outer `g`"},
		{"self name, other case", `package p
func G() {}
func f() { g := func() { G() }; g() }`, "refers to an outer `G`"},
		{"defer nested block", `package p
func f() {
	if true {
		y := 3
		defer func() { _ = y }()
	}
}`, "declared in a nested block"},
		{"func type", `package p
func f(g func()) {}`, "func values are not supported yet"},
	} {
		c := c
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			err := translateErr(t, c.src)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want error containing %q", err, c.want)
			}
			if strings.Contains(c.want, "escapes") || strings.HasPrefix(c.want, "is ") || strings.Contains(c.want, "bound to") {
				if !strings.Contains(err.Error(), item) {
					t.Errorf("diagnostic does not cite the escaping-closures sub-item: %v", err)
				}
			}
		})
	}
}

// A bound literal's body may use a struct field, or a local of its own,
// spelled like the binding: neither is hidden by the nested subprogram.
func TestFuncLitSelfNameNotHidden(t *testing.T) {
	t.Parallel()
	for _, src := range []string{`package p
type P struct{ step int }
func f() int {
	q := P{step: 3}
	step := func() int { return q.step + 1 }
	return step()
}`, `package p
func f() int {
	g := func() int { g := 1; return g }
	return g()
}`} {
		if err := translateErr(t, src); err != nil {
			t.Errorf("unexpected rejection: %v\n%s", err, src)
		}
	}
}

// Without type information no literal can be classified.
func TestFuncLitNeedsTypeInfo(t *testing.T) {
	t.Parallel()
	_, err := transExpr(&ast.FuncLit{Type: &ast.FuncType{Params: &ast.FieldList{}}, Body: &ast.BlockStmt{}})
	if err == nil || !strings.Contains(err.Error(), "needs type information") {
		t.Fatalf("got %v", err)
	}
	if got := describeLit(&ast.FuncLit{}); got != "`func`" {
		t.Errorf("describeLit of a signature-less literal = %q", got)
	}
	tr := &translator{}
	if tr.boundLitCallee(&ast.Ident{Name: "f"}) != nil {
		t.Error("boundLitCallee without info")
	}
	if l, err := tr.deferLocals(&ast.CallExpr{Fun: &ast.Ident{Name: "f"}}); l != nil || err != nil {
		t.Errorf("deferLocals without info = %v, %v", l, err)
	}
}

// A literal's parameter or result of an unsupported type fails the
// translation of that literal.
func TestFuncLitBadSignature(t *testing.T) {
	t.Parallel()
	for _, src := range []string{`package p
func f() { func(x complex128) {}(1) }`, `package p
func f() { _ = func() complex128 { return 1 }() }`, `package p
func f() { func() { var z complex128; _ = z }() }`} {
		if err := translateErr(t, src); err == nil || !strings.Contains(err.Error(), "unsupported type") {
			t.Errorf("got %v for\n%s", err, src)
		}
	}
}
