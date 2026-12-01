package emit

import (
	"strings"
	"testing"
)

// Package initialisation runs before main's body: call-initialised
// vars in InitOrder, then every init func in source order; main's head
// defines that read package state stay in the body, after it.
func TestEmitInitFuncsRunBeforeMain(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
var g = 1
var b = f()
var a = 10
func f() int { return a + 1 }
func init() { g++ }
func init() { g = g * 10 }
func main() {
	k := 3
	first := g
	fmt.Println(first, k, b)
}`)
	wantInOrder(t, out,
		"G : Gada.Core.Ints.Int := 1;",
		"A : Gada.Core.Ints.Int := 10;",
		"B : Gada.Core.Ints.Int := 0;",
		"procedure Gada_Init_1 is",
		"G := G + 1;",
		"procedure Gada_Init_2 is",
		"K : Gada.Core.Ints.Int := 3;",
		"begin",
		"B := F;",
		"Gada_Init_1;",
		"Gada_Init_2;",
		"First : Gada.Core.Ints.Int := G;")
}

// Without package initialisation main's head defines stay in its
// declarative part.
func TestEmitMainDeclsWithoutPackageInit(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
var g = 1
func two() int { return 2 }
func main() {
	first := g
	second := two()
	fmt.Println(first, second)
}`)
	head, _, _ := strings.Cut(out[strings.Index(out, "end Two;"):], "begin")
	if !strings.Contains(head, "First : Gada.Core.Ints.Int := G;") ||
		!strings.Contains(head, "Second : Gada.Core.Ints.Int := Two;") {
		t.Fatalf("head defines left main's declarative part:\n%s", out)
	}
}

// A non-main package calls its init funcs in the body's elaboration.
func TestEmitInitFuncsInLibraryPackage(t *testing.T) {
	t.Parallel()
	pkg := mustTranslate(t, `package lib
var n int
func init() { n = 7 }
func Get() int { return n }`)
	files, err := PackageFiles(pkg)
	if err != nil {
		t.Fatalf("emit: %v", err)
	}
	wantInOrder(t, files["main.adb"], "procedure Gada_Init_1 is", "N := 7;", "begin", "Gada_Init_1;", "end Lib;")
}
