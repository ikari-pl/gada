package translate

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"

	"github.com/gada-lang/gada/compiler/internal/ir"
)

// An alias is its target type everywhere; no TypeDecl is produced.
func TestTypeAliasLowersToTarget(t *testing.T) {
	t.Parallel()
	f := typedFile(t, `package p
type U = uint64
type P = Point
type Point struct{ X int }
func dbl(x U) U { return x * 2 }
func pt(p P) int { return p.X }
var v U = 3`)
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ir.TypeDecl:
			if d.Name != "Point" {
				t.Fatalf("alias %s produced a TypeDecl", d.Name)
			}
		case *ir.Function:
			if d.Name == "dbl" {
				if it, ok := d.Params[0].Type.(*ir.IntType); !ok || it.Kind != "uint64" {
					t.Fatalf("dbl param type = %#v, want uint64", d.Params[0].Type)
				}
			}
			if d.Name == "pt" {
				if nt, ok := d.Params[0].Type.(*ir.NamedType); !ok || nt.Name != "Point" {
					t.Fatalf("pt param type = %#v, want Point", d.Params[0].Type)
				}
			}
		case *ir.VarDecl:
			if it, ok := d.Type.(*ir.IntType); !ok || it.Kind != "uint64" {
				t.Fatalf("var type = %#v, want uint64", d.Type)
			}
		}
	}
	// A defined type over a sized kind is still rejected.
	if err := translateErr(t, `package p
type U uint64`); err == nil || !strings.Contains(err.Error(), "a defined type over uint64") {
		t.Fatalf("defined uint64 type: got %v", err)
	}
}

func TestTypeAliasRejections(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ src, want string }{
		{`package p
type S = struct{ X int }
func f(s S) {}`, "alias S: unsupported target type"},
		{`package p
type C = complex128`, "unsupported type"},
	} {
		if err := translateErr(t, c.src); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("got %v, want error containing %q", err, c.want)
		}
	}
}

// translateErr type-checks src and returns translate's error.
func translateErr(t *testing.T, src string) error {
	t.Helper()
	fset := token.NewFileSet()
	af, err := parser.ParseFile(fset, "x.go", src, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs:  map[*ast.Ident]types.Object{},
		Uses:  map[*ast.Ident]types.Object{},
	}
	conf := types.Config{Importer: importer.Default()}
	if _, err := conf.Check("p", fset, []*ast.File{af}, info); err != nil {
		t.Fatalf("typecheck: %v", err)
	}
	_, err = File(af, info)
	return err
}

// A conversion through an alias of a numeric kind is a numeric
// conversion to the target kind; a struct alias names its target in
// composite literals and receivers.
func TestTypeAliasConversionLiteralReceiver(t *testing.T) {
	t.Parallel()
	f := typedFile(t, `package p
type U = uint64
type PT = Point
type Point struct{ X int }
func (p PT) Get() int { return p.X }
func (p *PT) Set() { p.X = 1 }
func conv(x int) U { return U(x) }
func lit() Point { return PT{X: 3} }`)
	for _, d := range f.Decls {
		fn, ok := d.(*ir.Function)
		if !ok {
			continue
		}
		switch fn.Name {
		case "Get", "Set":
			if fn.Receiver == nil || fn.Receiver.Type != "Point" {
				t.Fatalf("%s receiver = %#v, want Point", fn.Name, fn.Receiver)
			}
		case "conv":
			c, ok := fn.Body[0].(*ir.Return).Results[0].(*ir.Convert)
			if !ok {
				t.Fatalf("conv body = %#v, want a Convert", fn.Body[0])
			}
			if it, ok := c.To.(*ir.IntType); !ok || it.Kind != "uint64" {
				t.Fatalf("conv target = %#v, want uint64", c.To)
			}
		case "lit":
			sl, ok := fn.Body[0].(*ir.Return).Results[0].(*ir.StructLit)
			if !ok || sl.TypeName != "Point" {
				t.Fatalf("lit body = %#v, want a Point literal", fn.Body[0])
			}
		}
	}
}

// Without *types.Info a type name is carried as written.
func TestUnaliasTypeNameWithoutInfo(t *testing.T) {
	t.Parallel()
	tr := &translator{}
	if got := tr.unaliasTypeName(&ast.Ident{Name: "PT"}); got != "PT" {
		t.Fatalf("got %q, want PT", got)
	}
}

// An alias of an unnamed struct type has no declared name to map to;
// its literal keeps the alias name (the emitter rejects it loudly).
func TestUnaliasTypeNameOfUnnamedTarget(t *testing.T) {
	t.Parallel()
	f := typedFile(t, `package p
type S = struct{ X int }
func lit() int { return S{X: 3}.X }`)
	for _, d := range f.Decls {
		if fn, ok := d.(*ir.Function); ok && fn.Name == "lit" {
			sel := fn.Body[0].(*ir.Return).Results[0].(*ir.Selector)
			if sl, ok := sel.X.(*ir.StructLit); !ok || sl.TypeName != "S" {
				t.Fatalf("lit body = %#v, want an S literal", sel.X)
			}
		}
	}
}
