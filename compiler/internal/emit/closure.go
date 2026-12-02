package emit

// Non-escaping function literals (roadmap/09-language-completeness.md,
// closures item, sub-item "Non-escaping function literals as nested
// subprograms"; ADR-0013 decisions 1, 2, 7 and 10).
//
// The translator lets through only literals that cannot outlive their
// frame (*ir.FuncLit). Each lowers to a nested Ada subprogram declared
// in the innermost declarative region that is open where the literal
// appears, so its body sees exactly the variables Go's scoping gives
// it and reads and writes them in place (Ada up-level access is Go's
// capture by reference):
//
//   - bound once (`inc := func() { n++ }`): the define declares the
//     subprogram `Inc` instead of a variable, in the head-of-body
//     region or in the define's declare block; each `inc()` is a plain
//     call;
//   - called immediately (`func() int { … }()`): the subprogram
//     `Gada_Lit_<n>` is declared just before the define that uses it,
//     or in a declare block wrapping the statement that does;
//   - deferred (`defer func() { … }()`): the subprogram is declared with
//     the defer site's closure (defer.go), which calls it when the site
//     is armed. The translator lists the body variables it reads
//     (DeferStmt.Locals); each must be declared in the function's
//     declarative region, where the site lives.
//
// A literal is emitted through emitSubprogram like a top-level
// function, so defers, panic frames, recover() and results behave the
// same. The per-subprogram emitter state is saved around it, and the
// enclosing function's variable types seed the literal's own.
//
// No access value of a nested subprogram is ever taken except the
// existing Defer_Block one, whose lifetime is bounded by the
// declaring block; so the lowering needs no allocation and no access
// type, which is also why -mode=spark (ADR-0013 decision 10) accepts
// it unchanged once that mode exists.

import (
	"fmt"

	"github.com/gada-lang/gada/compiler/internal/ir"
)

// subpFrame is the per-subprogram emitter state that emitting a nested
// literal must not disturb.
type subpFrame struct {
	pendingRecvs     []pendingChanRecv
	pendingAsserts   []pendingTypeAssert
	pendingHead      []pendingHeadInit
	deferredDecls    map[string]bool
	unboundedStrings map[string]bool
	localTypes       map[string]ir.Type
	curFn            *ir.Function
	curPanicFrame    bool
	curRecoverToken  bool
	loopStack        []*loopFrame
	inMainExitLoop   bool
	headNames        map[string]bool
	bodyExit         string
	resultAlias      map[string]string
}

func (e *emitter) saveFrame() subpFrame {
	return subpFrame{
		pendingRecvs:     e.pendingRecvs,
		pendingAsserts:   e.pendingAsserts,
		pendingHead:      e.pendingHead,
		deferredDecls:    e.deferredDecls,
		unboundedStrings: e.unboundedStrings,
		localTypes:       e.localTypes,
		curFn:            e.curFn,
		curPanicFrame:    e.curPanicFrame,
		curRecoverToken:  e.curRecoverToken,
		loopStack:        e.loopStack,
		inMainExitLoop:   e.inMainExitLoop,
		headNames:        e.headNames,
		bodyExit:         e.bodyExit,
		resultAlias:      e.resultAlias,
	}
}

func (e *emitter) restoreFrame(f subpFrame) {
	e.pendingRecvs = f.pendingRecvs
	e.pendingAsserts = f.pendingAsserts
	e.pendingHead = f.pendingHead
	e.deferredDecls = f.deferredDecls
	e.unboundedStrings = f.unboundedStrings
	e.localTypes = f.localTypes
	e.curFn = f.curFn
	e.curPanicFrame = f.curPanicFrame
	e.curRecoverToken = f.curRecoverToken
	e.loopStack = f.loopStack
	e.inMainExitLoop = f.inMainExitLoop
	e.headNames = f.headNames
	e.bodyExit = f.bodyExit
	e.resultAlias = f.resultAlias
}

// litFunc is the subprogram a literal lowers to (one per literal, so a
// rewrite made by the pre-pass is the one emitted).
func (e *emitter) litFunc(lit *ir.FuncLit) *ir.Function {
	if fn, ok := e.litFuncs[lit]; ok {
		return fn
	}
	if e.litFuncs == nil {
		e.litFuncs = map[*ir.FuncLit]*ir.Function{}
	}
	fn := &ir.Function{Name: lit.Name, Params: lit.Params, Results: lit.Results, Body: lit.Body}
	e.litFuncs[lit] = fn
	return fn
}

// emitLitSubprogram declares lit's nested subprogram at the current
// indent (a declarative region), once.
func (e *emitter) emitLitSubprogram(lit *ir.FuncLit) {
	if e.err != nil || e.litDeclared[lit] {
		return
	}
	if e.litDeclared == nil {
		e.litDeclared = map[*ir.FuncLit]bool{}
	}
	e.litDeclared[lit] = true
	saved := e.saveFrame()
	e.outerLocals = copyTypes(e.localTypes)
	e.outerUnbounded = copyBools(e.unboundedStrings)
	e.loopStack = nil
	e.inMainExitLoop = false
	e.bodyExit = ""
	e.emitSubprogram(e.litFunc(lit))
	e.restoreFrame(saved)
}

func copyTypes(m map[string]ir.Type) map[string]ir.Type {
	out := make(map[string]ir.Type, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func copyBools(m map[string]bool) map[string]bool {
	out := make(map[string]bool, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// seedOuterScope makes the enclosing function's variables visible to
// the literal being emitted (populateLocals; the literal's parameters
// and results are recorded after and shadow them).
func (e *emitter) seedOuterScope() {
	if e.outerLocals == nil {
		return
	}
	for n, t := range e.outerLocals {
		e.localTypes[n] = t
	}
	for n, v := range e.outerUnbounded {
		if v {
			e.unboundedStrings[n] = true
		}
	}
	e.outerLocals, e.outerUnbounded = nil, nil
}

// boundLit returns the literal a define binds (`f := func(…) {…}`).
func boundLit(a *ir.Assign) *ir.FuncLit {
	if !a.Define || len(a.LHS) != 1 || len(a.RHS) != 1 {
		return nil
	}
	fl, ok := a.RHS[0].(*ir.FuncLit)
	if !ok {
		return nil
	}
	return fl
}

// exprLits appends the function literals in xs (not those nested in a
// literal's body: each is declared inside its enclosing literal).
func exprLits(out []*ir.FuncLit, xs ...ir.Expr) []*ir.FuncLit {
	for _, x := range xs {
		exprAny(x, func(y ir.Expr) bool {
			if fl, ok := y.(*ir.FuncLit); ok {
				out = append(out, fl)
			}
			return false
		})
	}
	return out
}

// callsLit reports whether x calls a function literal, immediately or
// through a local bound to one.
func callsLit(x ir.Expr) bool {
	return exprAny(x, func(y ir.Expr) bool {
		c, ok := y.(*ir.Call)
		if !ok {
			return false
		}
		_, imm := c.Fun.(*ir.FuncLit)
		return imm || c.Lit != nil
	})
}

// definesCallLit reports whether a head define calls a literal. Such a
// define ends the head-of-body run: the literal may read a variable
// whose initialisation is deferred to the body (an out-call result),
// so the call must run where the define is, not while the declarative
// region elaborates.
func definesCallLit(a *ir.Assign) bool {
	for _, x := range a.RHS {
		if callsLit(x) {
			return true
		}
	}
	return false
}

// stmtLits returns the literals s itself evaluates, which emitStmt
// declares in a block around s. A define's literals are declared by
// emitVarDecl, a deferred call's by its defer site, and a nested
// statement list's by that list's own statements.
func (e *emitter) stmtLits(s ir.Stmt) []*ir.FuncLit {
	var out []*ir.FuncLit
	switch s := s.(type) {
	case *ir.Assign:
		if !s.Define {
			out = exprLits(out, s.LHS...)
			out = exprLits(out, s.RHS...)
		}
	case *ir.Call:
		out = exprLits(out, s)
	case *ir.BuiltinCall:
		out = exprLits(out, s)
	case *ir.ExprStmt:
		out = exprLits(out, s.X)
	case *ir.Return:
		out = exprLits(out, s.Results...)
	case *ir.ChanSend:
		out = exprLits(out, s.Chan, s.Value)
	case *ir.If:
		// A define in the init scopes over the condition, which emitIf
		// then emits as a statement of its own.
		if a, ok := s.Init.(*ir.Assign); ok && a.Define {
			break
		}
		if s.Init != nil {
			out = append(out, e.stmtLits(s.Init)...)
		}
		out = exprLits(out, s.Cond)
	case *ir.RangeStmt:
		out = exprLits(out, s.X)
	case *ir.TypeSwitch:
		out = exprLits(out, s.X)
	case *ir.GoStmt:
		if c, ok := s.Call.(*ir.Call); ok {
			out = exprLits(out, c.Args...)
		}
	case *ir.For:
		var lits []*ir.FuncLit
		for _, c := range []ir.Stmt{s.Init, s.Post} {
			if c != nil {
				lits = append(lits, e.stmtLits(c)...)
				if a, ok := c.(*ir.Assign); ok && a.Define {
					lits = exprLits(lits, a.RHS...)
				}
			}
		}
		lits = exprLits(lits, s.Cond)
		if len(lits) > 0 {
			e.fail(fmt.Errorf("emit: a function literal in a for clause (init, condition or post statement) is not supported yet; call it from the loop body (roadmap/09-language-completeness.md, closures item)"))
		}
	case *ir.SelectStmt:
		var lits []*ir.FuncLit
		for _, c := range s.Cases {
			lits = exprLits(lits, c.Chan, c.Value)
		}
		if len(lits) > 0 {
			e.fail(fmt.Errorf("emit: a function literal in a select case is not supported yet (roadmap/09-language-completeness.md, closures item)"))
		}
	}
	var undeclared []*ir.FuncLit
	for _, fl := range out {
		if !e.litDeclared[fl] {
			undeclared = append(undeclared, fl)
		}
	}
	return undeclared
}

// emitWithLits emits s inside a declare block that declares the
// literals s evaluates, and reports whether it did.
func (e *emitter) emitWithLits(s ir.Stmt) bool {
	lits := e.stmtLits(s)
	if len(lits) == 0 || e.err != nil {
		return false
	}
	e.println("declare")
	e.indent++
	for _, fl := range lits {
		e.emitLitSubprogram(fl)
	}
	e.indent--
	e.println("begin")
	e.indent++
	e.emitStmt(s)
	e.indent--
	e.println("end;")
	return true
}

// emitLitRef renders a literal used as a callee: the name of its
// subprogram, which must already be declared.
func (e *emitter) emitLitRef(fl *ir.FuncLit) string {
	if !e.litDeclared[fl] {
		e.fail(fmt.Errorf("emit: function literal %s used where no declaration can be placed for it (internal error)", fl.Name))
		return ""
	}
	return adaIdent(fl.Name)
}

// checkDeferLocals rejects a deferred call that reads a body variable
// not declared in the function's declarative region: the deferred call
// is hoisted there and could not see it.
func (e *emitter) checkDeferLocals(d *ir.DeferStmt) bool {
	for _, n := range d.Locals {
		if !e.headNames[n] {
			e.fail(fmt.Errorf("emit: a deferred call reads `%s`, which is declared after the first statement of the function body (or by a define that needs its own block); a deferred call can reach only variables declared before the body's first statement yet (docs/imperfections.md)", n))
			return false
		}
	}
	return true
}

// declNames is the set of Go names a run of head defines declares.
func declNames(decls []*ir.Assign) map[string]bool {
	out := map[string]bool{}
	for _, a := range decls {
		for _, l := range a.LHS {
			if id, ok := l.(*ir.Ident); ok && id.Name != "_" {
				out[id.Name] = true
			}
		}
	}
	return out
}

// visitExprs calls visit on every expression the statements in stmts
// evaluate, nested statement lists included (not function literal
// bodies: visit sees the *ir.FuncLit itself).
func visitExprs(stmts []ir.Stmt, visit func(ir.Expr)) {
	var walk func(ir.Stmt)
	xs := func(es ...ir.Expr) {
		for _, x := range es {
			if x != nil {
				visit(x)
			}
		}
	}
	walk = func(s ir.Stmt) {
		switch s := s.(type) {
		case *ir.Assign:
			xs(s.LHS...)
			xs(s.RHS...)
		case *ir.Call:
			xs(s)
		case *ir.BuiltinCall:
			xs(s)
		case *ir.ExprStmt:
			xs(s.X)
		case *ir.Return:
			xs(s.Results...)
		case *ir.ChanSend:
			xs(s.Chan, s.Value)
		case *ir.If:
			walk(s.Init)
			xs(s.Cond)
			visitExprs(s.Then, visit)
			visitExprs(s.Else, visit)
		case *ir.For:
			walk(s.Init)
			xs(s.Cond)
			walk(s.Post)
			visitExprs(s.Body, visit)
		case *ir.RangeStmt:
			xs(s.X)
			visitExprs(s.Body, visit)
		case *ir.DeferStmt:
			walk(s.Call)
		case *ir.GoStmt:
			walk(s.Call)
		case *ir.TypeSwitch:
			xs(s.X)
			for _, c := range s.Cases {
				visitExprs(c.Body, visit)
			}
		case *ir.SelectStmt:
			for _, c := range s.Cases {
				xs(c.Chan, c.Value)
				visitExprs(c.Body, visit)
			}
		}
	}
	for _, s := range stmts {
		walk(s)
	}
}

// funcLits returns every function literal under stmts, nested literals
// included, in source order.
func funcLits(stmts []ir.Stmt) []*ir.FuncLit {
	var out []*ir.FuncLit
	visitExprs(stmts, func(x ir.Expr) {
		for _, fl := range exprLits(nil, x) {
			out = append(out, fl)
			out = append(out, funcLits(fl.Body)...)
		}
	})
	return out
}

// mentionsDeep reports whether any statement of stmts, or any function
// literal in them, mentions the identifier name (case-insensitively:
// Ada identifiers are).
func mentionsDeep(stmts []ir.Stmt, name string) bool {
	names := lowerSet([]string{name})
	found := false
	visitExprs(stmts, func(x ir.Expr) {
		if found {
			return
		}
		if mentionsAny([]ir.Expr{x}, names) {
			found = true
			return
		}
		for _, fl := range exprLits(nil, x) {
			if mentionsDeep(fl.Body, name) {
				found = true
				return
			}
		}
	})
	return found
}

// hoistDeferCaptures moves to the function's declarative region each
// variable a deferred call reads (DeferStmt.Locals) that a define after
// the head of the body declares, so the hoisted deferred call can see
// it: the define becomes a declaration of the Go zero value at the
// head plus a plain assignment where it stood. Moving the declaration
// up is unobservable when nothing before the define mentions the name
// (an earlier mention could be an outer variable the hoisted one would
// hide); such a variable, or a define of another shape, stays where it
// is and checkDeferLocals rejects the deferred call. stop is the head
// run's extra stop predicate (splitDecls).
func hoistDeferCaptures(fn *ir.Function, stop ...func(*ir.Assign) bool) *ir.Function {
	decls, _ := splitDecls(fn.Body, stop...)
	head := declNames(decls)
	var need []string
	seen := map[string]bool{}
	for _, d := range collectDefers(fn.Body) {
		for _, n := range d.Locals {
			if !head[n] && !seen[n] {
				seen[n] = true
				need = append(need, n)
			}
		}
	}
	if len(need) == 0 {
		return fn
	}
	body := append([]ir.Stmt(nil), fn.Body...)
	var front []ir.Stmt
	for _, n := range need {
		for i, st := range body {
			a, ok := st.(*ir.Assign)
			if !ok || !a.Define || len(a.LHS) != 1 || len(a.RHS) != 1 || isRedeclared(a, 0) {
				continue
			}
			if id, ok := a.LHS[0].(*ir.Ident); !ok || id.Name != n {
				continue
			}
			t := declaredType(a)
			if _, lit := a.RHS[0].(*ir.FuncLit); lit || t == nil || mentionsDeep(body[:i], n) {
				break
			}
			front = append(front, &ir.Assign{LHS: []ir.Expr{&ir.Ident{Name: n}}, Define: true,
				RHS: []ir.Expr{&ir.ZeroVal{Type: t}}, Types: []ir.Type{t}})
			body[i] = &ir.Assign{LHS: a.LHS, RHS: a.RHS}
			break
		}
	}
	if len(front) == 0 {
		return fn
	}
	out := *fn
	out.Body = append(front, body...)
	return &out
}

// litCalleeRecovers reports whether a deferred call's callee is a
// function literal that calls recover() itself.
func litCalleeRecovers(c *ir.Call) (recovers, isLit bool) {
	if fl, ok := c.Fun.(*ir.FuncLit); ok {
		return bodyCallsRecover(fl.Body), true
	}
	if c.Lit != nil {
		return bodyCallsRecover(c.Lit.Body), true
	}
	return false, false
}
