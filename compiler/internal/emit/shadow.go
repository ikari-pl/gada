package emit

// Self-referential shadowing defines (roadmap/09-language-completeness.md,
// "Statements": `:=` anywhere).
//
// Go's `x := x + 1` declares a new x whose initialiser reads the *outer*
// x: the new name's scope starts after the define. In Ada a declared
// object is hidden from its own declaration onwards, so the
// straightforward
//
//	declare
//	   X : Integer := X + 1;     -- error: X used before end of its declaration
//
// does not compile, and a define whose initialiser is deferred to the
// block body (an out-call `v, ok := f(v)`, a receive, a comma-ok
// assertion) would silently read the new, uninitialised object. Such a
// define is lowered in two scopes: the outer one declares the value
// under a hidden name, while the Go name still denotes the outer
// variable, and runs any deferred initialiser; the inner one makes the
// Go name an Ada 2022 subtype-less renaming of the hidden object:
//
//	declare
//	   Gada_Shadow_1 : Integer := X + 1;
//	begin
//	   declare
//	      X renames Gada_Shadow_1;
//	   begin
//	      <the rest of the Go block>
//	   end;
//	end;
//
// The rename is the same object, so later assignments to x and reads
// of it behave as for any local.

import (
	"fmt"
	"strings"

	"github.com/gada-lang/gada/compiler/internal/ir"
)

// definedNames returns the names a's define introduces (not `_`, not a
// redeclared existing variable).
func definedNames(a *ir.Assign) []string {
	var out []string
	for i, l := range a.LHS {
		id, ok := l.(*ir.Ident)
		if !ok || id.Name == "_" || isRedeclared(a, i) {
			continue
		}
		out = append(out, id.Name)
	}
	return out
}

// mentionsAny reports whether any of xs mentions an identifier in names
// (keys lowercased: Ada identifiers are case-insensitive, so `X := x`
// collides too).
func mentionsAny(xs []ir.Expr, names map[string]bool) bool {
	if len(names) == 0 {
		return false
	}
	for _, x := range xs {
		if exprAny(x, func(y ir.Expr) bool {
			id, ok := y.(*ir.Ident)
			return ok && names[strings.ToLower(id.Name)]
		}) {
			return true
		}
	}
	return false
}

// lowerSet is names as a lowercased set.
func lowerSet(names []string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[strings.ToLower(n)] = true
	}
	return m
}

// namedResultSet is the lowercased set of fn's named results.
func namedResultSet(fn *ir.Function) map[string]bool {
	var names []string
	for _, r := range fn.Results {
		if r.Name != "" && r.Name != "_" {
			names = append(names, r.Name)
		}
	}
	return lowerSet(names)
}

// definesShadow reports whether the define a reads a name it declares,
// i.e. the outer variable it shadows.
func definesShadow(a *ir.Assign) bool {
	return a.Define && mentionsAny(a.RHS, lowerSet(definedNames(a)))
}

// emitShadowingDefine lowers the shadowing define a followed by the
// rest of its Go block (see the file comment).
func (e *emitter) emitShadowingDefine(a *ir.Assign, rest []ir.Stmt) {
	names := definedNames(a)
	hidden := make(map[string]string, len(names))
	renamed := *a
	renamed.LHS = make([]ir.Expr, len(a.LHS))
	for i, l := range a.LHS {
		renamed.LHS[i] = l
		id, ok := l.(*ir.Ident)
		if !ok || id.Name == "_" || isRedeclared(a, i) {
			continue
		}
		e.discardSeq++
		h := fmt.Sprintf("gada_Shadow_%d", e.discardSeq)
		hidden[id.Name] = h
		renamed.LHS[i] = &ir.Ident{Name: h}
	}
	// The renamed define declares fresh names, so it no longer shadows
	// and goes through the ordinary scoped-define path, with the rest
	// of the block nested in the rename scope.
	// The outer variables' types come back when the Go block ends.
	type saved struct {
		t       ir.Type
		hasT    bool
		unbound bool
	}
	outer := make(map[string]saved, len(names))
	for _, n := range names {
		t, ok := e.localTypes[n]
		outer[n] = saved{t, ok, e.unboundedStrings[n]}
	}
	defer func() {
		for n, sv := range outer {
			if sv.hasT {
				e.localTypes[n] = sv.t
			} else {
				delete(e.localTypes, n)
			}
			if sv.unbound {
				e.unboundedStrings[n] = true
			} else {
				delete(e.unboundedStrings, n)
			}
		}
	}()
	savedRecvs, savedAsserts, savedHead := e.pendingRecvs, e.pendingAsserts, e.pendingHead
	e.pendingRecvs, e.pendingAsserts, e.pendingHead = nil, nil, nil
	e.println("declare")
	e.indent++
	e.recordDefine(&renamed)
	e.emitVarDecl(&renamed)
	e.indent--
	e.println("begin")
	e.indent++
	e.drainPending()
	e.println("declare")
	e.indent++
	for _, n := range names {
		h := hidden[n]
		if t, ok := e.localTypes[h]; ok {
			e.localTypes[n] = t
		} else {
			delete(e.localTypes, n)
		}
		if e.unboundedStrings[h] {
			e.unboundedStrings[n] = true
		} else {
			delete(e.unboundedStrings, n)
		}
		e.println(adaIdent(n) + " renames " + adaIdent(h) + ";")
	}
	e.indent--
	e.println("begin")
	e.indent++
	e.emitStmtListOrNull(rest)
	e.indent--
	e.println("end;")
	e.indent--
	e.println("end;")
	e.pendingRecvs, e.pendingAsserts, e.pendingHead = savedRecvs, savedAsserts, savedHead
}
