package translate

import (
	"strings"
	"testing"

	"github.com/gada-lang/gada/compiler/internal/ir"
)

// Each `func init()` gets its own hidden name, in source order.
func TestInitFuncsGetHiddenNames(t *testing.T) {
	t.Parallel()
	f := typedFile(t, `package p
func init() {}
func helper() {}
func init() {}
type T struct{}
func (T) init() {}`)
	var names []string
	var inits int
	for _, d := range f.Decls {
		if fn, ok := d.(*ir.Function); ok {
			names = append(names, fn.Name)
			if fn.IsInitFunc() {
				inits++
			}
		}
	}
	want := []string{ir.InitFuncName(1), "helper", ir.InitFuncName(2), "init"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("function names = %q, want %q", names, want)
	}
	if inits != 2 {
		t.Fatalf("%d init funcs, want 2 (a method named init is not one)", inits)
	}
}

// Initialised package vars follow types.Info.InitOrder; uninitialised
// ones keep their place.
func TestPackageVarsInInitOrder(t *testing.T) {
	t.Parallel()
	f := typedFile(t, `package p
var z int
var b = f()
var _ = g()
var a = 10
var c = a + 1
func f() int { return c }
func g() int { return 0 }`)
	var names []string
	for _, d := range f.Decls {
		if vd, ok := d.(*ir.VarDecl); ok {
			names = append(names, vd.Name)
		}
	}
	// Go picks the earliest-declared var that is ready: b is not (it
	// reads c through f), the blank `_ = g()` is, then a, c, b.
	got := strings.Join(names, ",")
	if want := "z,gada_Blank_1,a,c,b"; got != want {
		t.Fatalf("var order = %s", got)
	}
}
