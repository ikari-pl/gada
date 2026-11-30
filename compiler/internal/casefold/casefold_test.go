package casefold

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"

	"github.com/gada-lang/gada/compiler/internal/emit"
)

// check type-checks src (one file, main.go) and runs Check on it.
func check(t *testing.T, src string) []Collision {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "main.go", src, 0)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	info := &types.Info{
		Defs:      map[*ast.Ident]types.Object{},
		Uses:      map[*ast.Ident]types.Object{},
		Implicits: map[ast.Node]types.Object{},
	}
	conf := types.Config{Importer: importer.Default()}
	if _, err := conf.Check("main", fset, []*ast.File{f}, info); err != nil {
		t.Fatalf("typecheck: %v", err)
	}
	return Check(fset, []*ast.File{f}, info, emit.AdaIdent)
}

// want asserts the collisions, rendered, are exactly the given
// "<line>:<col> <name>/<other>" triples, in order.
func want(t *testing.T, got []Collision, triples ...string) {
	t.Helper()
	var have []string
	for _, c := range got {
		have = append(have, c.short(c.Pos)+" "+c.Name+"/"+c.OtherGo)
	}
	if strings.Join(have, ", ") != strings.Join(triples, ", ") {
		t.Fatalf("collisions = %q, want %q\n%v", have, triples, got)
	}
}

// TestNestedUseIsRejected: an inner x hides the outer X in Ada while
// the inner scope still reads X (the silent `2 2` miscompile).
func TestNestedUseIsRejected(t *testing.T) {
	t.Parallel()
	got := check(t, `package main
func main() {
	X := 1
	if X > 0 {
		x := X + 1
		println(x)
	}
	{
		x := 5
		println(x, X)
	}
}`)
	want(t, got, "5:3 x/X", "9:3 x/X")
	if s := got[0].String(); !strings.Contains(s, "x hides X in Ada, and X is used at 5:8") ||
		!strings.Contains(s, "Ada identifier X") || !strings.Contains(s, "(declared at 3:2)") ||
		!strings.Contains(s, "docs/imperfections.md") {
		t.Fatalf("message = %s", s)
	}
}

// TestNestedWithoutUseIsAccepted: folding names that never meet in Ada
// (the outer one is not referenced in the inner one's scope, a later
// local is not visible earlier, sibling scopes) compile as they are.
func TestNestedWithoutUseIsAccepted(t *testing.T) {
	t.Parallel()
	got := check(t, `package main
type Point struct{ X int }
func Total() int { return 1 }
func scale() int {
	point := 3
	total := point * 2
	return total
}
func main() {
	{
		n := 1
		println(n)
	}
	N := 2
	println(N, scale(), Total(), Point{X: 1}.X)
	for i := 0; i < 1; i++ {
		userID := i
		println(userID)
	}
	{
		userId := 3
		println(userId)
	}
}`)
	want(t, got)
}

// TestSameScopeIsRejected: two folding names in one Go scope are
// homographs in one Ada declarative region, whether used or not.
func TestSameScopeIsRejected(t *testing.T) {
	t.Parallel()
	got := check(t, `package main
var count = 1
func Count() int { return 2 }
func f(a, A int) int { return a }
func main() {
	v := 1
	V := 2
	println(v, V, f(1, 2))
}`)
	want(t, got, "3:6 Count/count", "4:11 A/a", "7:2 V/v")
	if s := got[0].String(); !strings.Contains(s, "declared in the same scope") {
		t.Fatalf("message = %s", s)
	}
}

// TestTypeUsesCount: a local spelled like a type collides when its
// scope names the type — explicitly (`p := P{…}`, `var q Q`) or through
// the declared type of a later object (`r := mkR()` declares `R2 : R`).
func TestTypeUsesCount(t *testing.T) {
	t.Parallel()
	got := check(t, `package main
type P struct{ X int }
type Q struct{ X int }
type R struct{ X int }
func mkR() []R { return nil }
func main() {
	p := P{X: 1}
	var q Q
	r := 0
	{
		r2 := mkR()
		println(len(r2))
	}
	println(p.X, q.X, r)
}`)
	want(t, got, "7:2 p/P", "8:6 q/Q", "9:2 r/R")
	if !strings.Contains(got[2].String(), "R is used at 11:3") {
		t.Fatalf("message = %s", got[2].String())
	}
}

// TestBareReturnUsesNamedResult: a bare return inside the inner scope
// returns the outer named result, which the inner local hides in Ada.
// Returns of a function literal are its own.
func TestBareReturnUsesNamedResult(t *testing.T) {
	t.Parallel()
	got := check(t, `package main
func f() (N int) {
	N = 1
	if N > 0 {
		n := 7
		println(n)
		return
	}
	return
}
func g() (M int) {
	{
		m := func() (k int) { return }
		println(m())
	}
	return 3
}
func main() { println(f(), g()) }`)
	want(t, got, "5:3 n/N")
	if !strings.Contains(got[0].String(), "N is used at 7:3") {
		t.Fatalf("message = %s", got[0].String())
	}
}

// TestAdaSpellingFolds: names are compared by their Ada spelling, so a
// reserved word's `_K` suffix folds too; constants (inlined), labels,
// fields, methods and imported package names have no Ada identifier of
// their own in scope and never collide.
func TestAdaSpellingFolds(t *testing.T) {
	t.Parallel()
	got := check(t, `package main
import "strings"
const K = 1
type T struct{ k int }
func (v T) Get() int { return v.k }
func main() {
	begin := 1
	begin_K := 2
	k := K
	Strings := strings.ToUpper("a")
	var y interface{} = 1
	switch X := y.(type) {
	case int:
		println(X)
	}
	get := T{k: 1}.Get()
L:
	for l := 0; l < 1; l++ {
		break L
	}
	println(begin, begin_K, k, Strings, get)
}`)
	want(t, got, "8:2 begin_K/begin")
}

// TestImplicitTypeSwitchVar: the per-clause variable of a type switch
// is an implicit object and is checked like any local.
func TestImplicitTypeSwitchVar(t *testing.T) {
	t.Parallel()
	got := check(t, `package main
func main() {
	var V interface{} = 1
	switch v := V.(type) {
	case int:
		println(v, V)
	}
}`)
	if len(got) != 1 || got[0].Name != "v" || got[0].OtherGo != "V" {
		t.Fatalf("got %v", got)
	}
}

// TestShortOtherFile: a position in another file is rendered in full.
func TestShortOtherFile(t *testing.T) {
	t.Parallel()
	c := Collision{Pos: token.Position{Filename: "a.go", Line: 1, Column: 1}}
	if got := c.short(token.Position{Filename: "b.go", Line: 2, Column: 3}); got != "b.go:2:3" {
		t.Fatalf("short = %q", got)
	}
	if got := c.short(token.Position{Filename: "a.go", Line: 2, Column: 3}); got != "2:3" {
		t.Fatalf("short = %q", got)
	}
}

// TestErrorAndNilInfo: Error is nil when nothing collides (or there is
// no type information) and lists every collision otherwise.
func TestErrorAndNilInfo(t *testing.T) {
	t.Parallel()
	if Check(token.NewFileSet(), nil, nil, emit.AdaIdent) != nil {
		t.Fatal("Check with nil info should report nothing")
	}
	if err := Error(token.NewFileSet(), nil, nil, emit.AdaIdent); err != nil {
		t.Fatalf("Error with nil info = %v", err)
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "main.go", "package main\nvar a, A = 1, 2\nvar b, B = 1, 2\nfunc main() {}\n", 0)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{}}
	if _, err := (&types.Config{}).Check("main", fset, []*ast.File{f}, info); err != nil {
		t.Fatal(err)
	}
	e := Error(fset, []*ast.File{f}, info, emit.AdaIdent)
	if e == nil || strings.Count(e.Error(), "\n  ") != 2 ||
		!strings.HasPrefix(e.Error(), "case-insensitive name collision:") {
		t.Fatalf("Error = %v", e)
	}
}

// TestMentionedTypes walks every composite type to its named parts.
func TestMentionedTypes(t *testing.T) {
	t.Parallel()
	pkg := types.NewPackage("p", "p")
	mk := func(n string) *types.Named {
		return types.NewNamed(types.NewTypeName(token.NoPos, pkg, n, nil), types.Typ[types.Int], nil)
	}
	a, b, c, d, e := mk("A"), mk("B"), mk("C"), mk("D"), mk("E")
	typ := types.NewStruct(nil, nil) // not walked: fields are spelled by their own declarations
	got := mentionedTypes(types.NewMap(types.NewPointer(a), types.NewSlice(b)))
	got = append(got, mentionedTypes(types.NewArray(c, 2))...)
	got = append(got, mentionedTypes(types.NewChan(types.SendRecv, d))...)
	got = append(got, mentionedTypes(e)...)
	got = append(got, mentionedTypes(typ)...)
	var names []string
	for _, o := range got {
		names = append(names, o.Name())
	}
	if strings.Join(names, ",") != "A,B,C,D,E" {
		t.Fatalf("mentionedTypes = %v", names)
	}
}
