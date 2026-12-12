package emit

import (
	"strings"
	"testing"
)

// Regression (lang_forward_call): a call to a function declared later
// in the file needs a spec ahead of the caller's body; Ada resolves a
// name only against what is declared before it.
func TestEmitForwardSpecsPrecedeBodies(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func g() int { return h() + 1 }
func main() { fmt.Println(g()) }
func h() int { return 2 }`)
	wantInOrder(t, out,
		"function G return Gada.Core.Ints.Int;",
		"function H return Gada.Core.Ints.Int;",
		"function G return Gada.Core.Ints.Int is",
		"return H + 1;",
		"function H return Gada.Core.Ints.Int is")
}

// Mutually recursive functions, multi-result procedures and plain
// procedures all get a spec matching their body's header.
func TestEmitForwardSpecsMutualRecursion(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func isEven(n int) bool {
	if n == 0 {
		return true
	}
	return isOdd(n - 1)
}
func isOdd(n int) bool {
	if n == 0 {
		return false
	}
	return isEven(n - 1)
}
func pair(n int) (int, int) { return n, n }
func say() { fmt.Println(isEven(4)) }
func main() { say() }`)
	wantInOrder(t, out,
		"function IsEven (N : Gada.Core.Ints.Int) return Boolean;",
		"function IsOdd (N : Gada.Core.Ints.Int) return Boolean;",
		"procedure Pair (N : Gada.Core.Ints.Int; Gada_Result_1 : out",
		"Gada.Core.Ints.Int; Gada_Result_2 : out Gada.Core.Ints.Int);",
		"procedure Say;",
		"function IsEven (N : Gada.Core.Ints.Int) return Boolean is",
		"return IsOdd (N - 1);",
		"function IsOdd (N : Gada.Core.Ints.Int) return Boolean is")
}

// A single sibling function cannot call a later one (main's body and
// the package initialisers come after it), so no spec is emitted.
func TestEmitForwardSpecsOmittedForOneFunction(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func h() int { return 2 }
func main() { fmt.Println(h()) }`)
	if strings.Contains(out, "function H return Gada.Core.Ints.Int;") {
		t.Fatalf("unexpected forward spec for a lone function:\n%s", out)
	}
}

// A non-main package body declares its functions ahead of the bodies
// too.
func TestEmitForwardSpecsInLibraryPackage(t *testing.T) {
	t.Parallel()
	pkg := mustTranslate(t, `package lib
func A() int { return b() }
func b() int { return 1 }`)
	files, err := PackageFiles(pkg)
	if err != nil {
		t.Fatalf("emit: %v", err)
	}
	wantInOrder(t, files["main.adb"],
		"function A return Gada.Core.Ints.Int;",
		"function B return Gada.Core.Ints.Int;",
		"function A return Gada.Core.Ints.Int is")
}

// Regression (lang_struct_var_init): in the Main_Types layout the
// function specs precede the package vars. A var's declaration freezes
// its type, and a function returning a tagged type is one of that
// type's primitives, which GNAT rejects after the freeze ("this
// primitive operation is declared too late").
func TestEmitMainTypesSpecsPrecedeGlobals(t *testing.T) {
	t.Parallel()
	pkg := mustTranslate(t, `package main
import "fmt"
type Point struct{ X, Y int }
func (p Point) Sum() int { return p.X + p.Y }
type Summer interface{ Sum() int }
func origin() Point { return Point{X: 1, Y: 2} }
var o = origin()
func main() {
	var s Summer = o
	fmt.Println(s.Sum())
}`)
	files, err := PackageFiles(pkg)
	if err != nil {
		t.Fatalf("emit: %v", err)
	}
	wantInOrder(t, files["main_types.ads"],
		"function Origin return Point;",
		"O : Point :=")
}
