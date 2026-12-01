// Package casefold rejects Go programs whose distinct names would
// denote one Ada identifier.
//
// Ada identifiers are case-insensitive, and the emitter keeps a Go
// identifier's spelling (emit.AdaIdent capitalises it and may append
// `_K`). Two Go objects whose Ada forms fold to the same identifier
// therefore meet in the emitted Ada:
//
//   - declared in one Go scope (two package-level names, two parameters,
//     two locals of one block), they are homographs in one Ada
//     declarative region — at best a GNAT error, at worst (overloadable
//     subprograms) a silent change of which one a call reaches;
//   - declared in nested scopes, the inner one *hides* the outer one in
//     Ada where Go keeps both visible, so a reference to the outer one
//     inside the inner one's scope silently reads the inner object
//     (`X := 1; { x := X + 1 }` computes x from itself).
//
// The second shape is only a problem when the outer object is actually
// referenced in the inner one's scope; a program with a type `Server`
// and an unrelated local `server` elsewhere compiles and runs as Go
// does, so it is accepted. Check reports every pair that collides, with
// both positions and both Go names (docs/imperfections.md, "Go names
// that differ only in case collide in Ada").
package casefold

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"sort"
	"strings"
)

// Collision is one pair of Go objects whose Ada names fold together.
type Collision struct {
	Pos      token.Position // the later (or inner) declaration
	Name     string         // its Go name
	Other    token.Position // the object it collides with
	OtherGo  string         // that object's Go name
	Ada      string         // the shared Ada identifier (as emitted for Name)
	RefAt    token.Position // where the hidden object is referenced (nested scopes only)
	sameDecl bool
}

func (c Collision) String() string {
	why := "they are declared in the same scope"
	if !c.sameDecl {
		why = fmt.Sprintf("%s hides %s in Ada, and %s is used at %s", c.Name, c.OtherGo, c.OtherGo, c.short(c.RefAt))
	}
	return fmt.Sprintf("%s: Go names %q and %q (declared at %s) both become the Ada identifier %s, "+
		"and Ada identifiers are case-insensitive: %s; rename one "+
		"(docs/imperfections.md, \"Go names that differ only in case collide in Ada\")",
		c.Pos, c.Name, c.OtherGo, c.short(c.Other), c.Ada, why)
}

// short renders p as line:column when it is in c's file.
func (c Collision) short(p token.Position) string {
	if p.Filename == c.Pos.Filename {
		return fmt.Sprintf("%d:%d", p.Line, p.Column)
	}
	return p.String()
}

// Check returns the case-folding collisions among the objects files
// declare, sorted by position. adaName maps a Go identifier to the Ada
// identifier the emitter spells for it.
func Check(fset *token.FileSet, files []*ast.File, info *types.Info, adaName func(string) string) []Collision {
	if info == nil {
		return nil
	}
	key := func(name string) string { return strings.ToLower(adaName(name)) }
	refs := references(files, info)

	var out []Collision
	check := func(obj types.Object) {
		if !named(obj) {
			return
		}
		k := key(obj.Name())
		local := obj.Parent()
		for sc := local; sc != nil && sc != types.Universe; sc = sc.Parent() {
			for _, n := range sc.Names() {
				if n == obj.Name() || key(n) != k {
					continue
				}
				other := sc.Lookup(n)
				if !named(other) {
					continue
				}
				// A pair in one scope is reported once, at the later
				// declaration. A local declared after obj in an
				// enclosing scope is not visible at obj (Go scopes start
				// after the declaration); package-level names are
				// visible everywhere.
				pkgScope := sc.Parent() == types.Universe
				if other.Pos() > obj.Pos() && (sc == local || !pkgScope) {
					continue
				}
				c := Collision{
					Pos: fset.Position(obj.Pos()), Name: obj.Name(),
					Other: fset.Position(other.Pos()), OtherGo: other.Name(),
					Ada: adaName(obj.Name()),
				}
				if sc == local {
					c.sameDecl = true
				} else {
					at, ok := firstRefWithin(refs[other], obj.Pos(), local.End())
					if !ok {
						continue
					}
					c.RefAt = fset.Position(at)
				}
				out = append(out, c)
			}
		}
	}
	for _, obj := range info.Defs {
		check(obj)
	}
	for _, obj := range info.Implicits {
		check(obj)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i].Pos, out[j].Pos
		if a.Filename != b.Filename {
			return a.Filename < b.Filename
		}
		return a.Offset < b.Offset
	})
	return out
}

// Error is Check as an error (nil when nothing collides), listing every
// collision on its own line.
func Error(fset *token.FileSet, files []*ast.File, info *types.Info, adaName func(string) string) error {
	cs := Check(fset, files, info, adaName)
	if len(cs) == 0 {
		return nil
	}
	lines := make([]string, len(cs))
	for i, c := range cs {
		lines[i] = c.String()
	}
	return fmt.Errorf("case-insensitive name collision:\n  %s", strings.Join(lines, "\n  "))
}

// named reports whether obj gets an Ada identifier of its own in scope:
// variables (locals, parameters, results, receivers, package vars),
// functions and types. Constants are inlined at each use and imported
// package names are qualified (Gada.Std.…), so neither has one; fields
// and methods have no scope (Parent is nil) and labels live apart.
func named(obj types.Object) bool {
	if obj == nil || obj.Name() == "_" || obj.Name() == "" || obj.Parent() == nil {
		return false
	}
	switch obj.(type) {
	case *types.Var, *types.Func, *types.TypeName:
		return true
	}
	return false
}

// references maps every object to the positions where the emitted Ada
// names it: its uses, the declarations of objects whose type mentions
// it (a type), and the bare returns that return it (a named result).
func references(files []*ast.File, info *types.Info) map[types.Object][]token.Pos {
	refs := map[types.Object][]token.Pos{}
	for id, obj := range info.Uses {
		refs[obj] = append(refs[obj], id.Pos())
	}
	for _, obj := range info.Defs {
		if obj == nil {
			continue
		}
		for _, tn := range mentionedTypes(obj.Type()) {
			refs[tn] = append(refs[tn], obj.Pos())
		}
	}
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			var ft *ast.FuncType
			var body *ast.BlockStmt
			switch fn := n.(type) {
			case *ast.FuncDecl:
				ft, body = fn.Type, fn.Body
			case *ast.FuncLit:
				ft, body = fn.Type, fn.Body
			default:
				return true
			}
			if ft.Results == nil || body == nil {
				return true
			}
			var results []types.Object
			for _, fld := range ft.Results.List {
				for _, nm := range fld.Names {
					if obj := info.Defs[nm]; obj != nil {
						results = append(results, obj)
					}
				}
			}
			if len(results) == 0 {
				return true
			}
			ast.Inspect(body, func(m ast.Node) bool {
				if _, lit := m.(*ast.FuncLit); lit {
					return false // its returns are its own
				}
				if r, ok := m.(*ast.ReturnStmt); ok && len(r.Results) == 0 {
					for _, obj := range results {
						refs[obj] = append(refs[obj], r.Pos())
					}
				}
				return true
			})
			return true
		})
	}
	return refs
}

// mentionedTypes lists the type names t is spelled with in Ada.
func mentionedTypes(t types.Type) []types.Object {
	var out []types.Object
	var walk func(types.Type)
	walk = func(t types.Type) {
		switch t := t.(type) {
		case *types.Named:
			out = append(out, t.Obj())
		case *types.Pointer:
			walk(t.Elem())
		case *types.Slice:
			walk(t.Elem())
		case *types.Array:
			walk(t.Elem())
		case *types.Map:
			walk(t.Key())
			walk(t.Elem())
		case *types.Chan:
			walk(t.Elem())
		}
	}
	walk(t)
	return out
}

// firstRefWithin returns the earliest of refs in [from, to).
func firstRefWithin(refs []token.Pos, from, to token.Pos) (token.Pos, bool) {
	best, ok := token.NoPos, false
	for _, p := range refs {
		if p >= from && p < to && (!ok || p < best) {
			best, ok = p, true
		}
	}
	return best, ok
}
