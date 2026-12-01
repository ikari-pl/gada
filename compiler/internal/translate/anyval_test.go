package translate

import (
	"testing"

	"github.com/gada-lang/gada/compiler/internal/ir"
)

// A panic argument and the concrete side of a comparison with an `any`
// convert to `any` (Go's implicit conversion); recover()'s result is
// typed `any`; untyped nil and `any` operands stay as they are.
// Regression for roadmap/09-language-completeness.md, panic(any)/
// recover() item (conformance lang_recover_no_panic).
func TestPanicAndAnyComparisonsBox(t *testing.T) {
	t.Parallel()
	body := funcBody(t, typedFile(t, `package p
import "errors"
func f(err error, s string) {
	r := recover()
	_ = r != 0
	_ = "x" == r
	_ = r == nil
	_ = r == r
	_ = s == "y"
	panic(5)
	panic(s)
	panic(err)
	panic(errors.New("e"))
	panic(r)
	panic(nil)
}`))
	def := body[0].(*ir.Assign)
	if _, ok := def.Types[0].(*ir.AnyType); !ok {
		t.Fatalf("r := recover() declares %#v, want AnyType", def.Types)
	}
	cmp := func(i int) *ir.BinOp { return body[i].(*ir.Assign).RHS[0].(*ir.BinOp) }
	boxed := func(x ir.Expr, from ir.Type) {
		t.Helper()
		c, ok := x.(*ir.Convert)
		if !ok {
			t.Fatalf("got %#v, want a Convert to any", x)
		}
		if _, ok := c.To.(*ir.AnyType); !ok {
			t.Fatalf("converts to %#v", c.To)
		}
		if from != nil && c.From.NodeKind() != from.NodeKind() {
			t.Fatalf("from %#v, want %#v", c.From, from)
		}
	}
	boxed(cmp(1).Y, &ir.IntType{})
	boxed(cmp(2).X, &ir.StringType{})
	if _, ok := cmp(3).Y.(*ir.Lit); !ok {
		t.Errorf("nil stays a literal: %#v", cmp(3).Y)
	}
	if _, ok := cmp(4).Y.(*ir.BuiltinCall); ok {
		t.Errorf("r == r: unexpected shape")
	}
	if _, ok := cmp(4).Y.(*ir.Convert); ok {
		t.Errorf("an `any` operand is not boxed again")
	}
	if _, ok := cmp(5).Y.(*ir.Convert); ok {
		t.Errorf("a comparison without an `any` is untouched")
	}
	arg := func(i int) ir.Expr { return body[i].(*ir.BuiltinCall).Args[0] }
	boxed(arg(6), &ir.IntType{})
	boxed(arg(7), &ir.StringType{})
	boxed(arg(8), &ir.ErrorType{})
	boxed(arg(9), &ir.ErrorType{})
	if _, ok := arg(10).(*ir.Ident); !ok {
		t.Errorf("panic(r) of an `any` is not boxed: %#v", arg(10))
	}
	if _, ok := arg(11).(*ir.Lit); !ok {
		t.Errorf("panic(nil) stays nil: %#v", arg(11))
	}
}

// Without type information nothing is boxed.
func TestBoxAnyWithoutInfo(t *testing.T) {
	t.Parallel()
	tr := &translator{}
	x := &ir.Ident{Name: "x"}
	if got := tr.boxAny(nil, x); got != x {
		t.Fatalf("got %#v", got)
	}
}
