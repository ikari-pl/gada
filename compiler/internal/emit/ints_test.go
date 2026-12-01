package emit

import (
	"strings"
	"testing"
)

// TestEmitIntIsGadaCoreInts pins ADR-0012's lowering of Go int: the
// type is Gada.Core.Ints.Int, an untyped constant passed to an
// overloaded Print or shifted by a variable count is qualified so it
// resolves, shift counts become Natural, and a Go int crossing into a
// stdlib port (which takes Ada Integer) is converted at the call.
func TestEmitIntIsGadaCoreInts(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import (
	"fmt"
	"strings"
)
func main() {
	n := 3
	one := 1
	fmt.Println(5, one<<n, 1<<n, one>>2)
	fmt.Println(strings.Repeat("ab", n), strings.Index("abc", "c"))
	bs := []byte("ab")
	bs[0] &^= 32
	fmt.Println(string(bs))
}`)
	wantInOrder(t, out,
		"with Gada.Core.Ints; use Gada.Core.Ints;",
		"N : Gada.Core.Ints.Int := 3;",
		"Print (Gada.Core.Ints.Int'(5));",
		"Print (Gada.Core.Ints.Shl (One, Natural (N)));",
		"Print (Gada.Core.Ints.Shl (Gada.Core.Ints.Int'(1), Natural (N)));",
		"Print (Gada.Core.Ints.Shr (One, 2));",
		`Print (Gada.Std.Strings.Repeat ("ab", Integer (N)));`,
		`Print (Gada.Core.Ints.Int (Gada.Std.Strings.Index ("abc", "c")));`,
		"and not 32")
}

// TestEmitIntHelpers covers the literal/non-literal split the boundary
// helpers make: a decimal literal needs no conversion.
func TestEmitIntHelpers(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ in, want string }{
		{"3", "3"}, {"N", "Natural (N)"}, {"(-1)", "Natural ((-1))"},
	} {
		if got := shiftCount(tc.in); got != tc.want {
			t.Errorf("shiftCount(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if isDecimalLit("") || isDecimalLit("-1") || !isDecimalLit("42") {
		t.Error("isDecimalLit misclassifies")
	}
	if got := rtIndex("I"); got != "Integer (I) + 1" {
		t.Errorf("rtIndex(I) = %q", got)
	}
	if got := rtIndex("0"); got != "0 + 1" {
		t.Errorf("rtIndex(0) = %q", got)
	}
	if adaOfBase("Boolean") != "Boolean" || adaOfBase("Int") != adaInt {
		t.Error("adaOfBase")
	}
	if strings.Contains(adaInt, "Integer") {
		t.Error("Go int must not map to Ada Integer (ADR-0012)")
	}
}
