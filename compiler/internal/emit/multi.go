package emit

// User multi-value functions, named results and the blank identifier
// (roadmap/09-language-completeness.md, "User multi-value returns,
// named results, blank identifiers").
//
// Lowering choice. A Go function with two or more results lowers to an
// Ada *procedure* whose results are trailing `out` parameters:
//
//	func divmod(a, b int) (q, r int)
//	procedure Divmod (A : Integer; B : Integer; Q : out Integer; R : out Integer)
//
// This is the shape the stdlib (value, error) ports already have
// (`Gada.Std.Strconv.Atoi (S, Value, Err)`), so every call site is
// shared between user and stdlib calls: `x, err := f()` declares the
// targets and passes them as out actuals (emitStdlibOutCallDecl),
// `x, err = f()` passes the existing variables, and `_` becomes a
// Discard_N local. Out parameters also carry Go's named-result
// semantics: a named result *is* the out parameter, a bare `return`
// leaves it as is, and a deferred call that writes it runs (as
// Defer_Block finalisation, when the procedure is left) before the
// by-copy write-back to the caller — Go's "deferred functions may
// modify named results" order. A function returning a record of the
// results was rejected: it needs one record type per signature, and
// the return value would be fixed before the defers run.
//
// A string result is an Unbounded_String out parameter (an Ada String
// out parameter is constrained by the caller's actual), matching the
// Unbounded_String locals that already stand for Go string variables.
//
// Single-result functions stay Ada functions; a named single result is
// a local returned by a bare `return`. When the function has deferred
// calls, its body runs in a block inside a loop that a Go `return`
// leaves after storing its operand in the result, and the function
// returns the result once the deferred calls ran (emitSubprogram), so
// a deferred literal that assigns it changes what the caller sees.

import (
	"fmt"
	"strings"

	"github.com/gada-lang/gada/compiler/internal/ir"
)

// isMultiResult reports whether fn lowers to an out-parameter
// procedure: a plain (non-method) function with two or more results.
func isMultiResult(fn *ir.Function) bool {
	return fn != nil && fn.Receiver == nil && len(fn.Results) > 1
}

// resultGoName is the Go-side name of fn's i-th result: the declared
// name for a named result, a synthetic `gada_Result_N` (Ada:
// Gada_Result_N) for an unnamed or blank one. Go code never refers to
// the synthetic names; only return lowering writes them.
func resultGoName(fn *ir.Function, i int) string {
	if n := fn.Results[i].Name; n != "" && n != "_" {
		return n
	}
	return hiddenGo("Result", i+1)
}

// hasNamedResults reports whether fn declares named results.
func hasNamedResults(fn *ir.Function) bool {
	for _, r := range fn.Results {
		if r.Name != "" && r.Name != "_" {
			return true
		}
	}
	return false
}

// paramAdaName is the Ada name of fn's i-th parameter. A blank or
// unnamed parameter (`func f(_ int)`) is unreferenced in Go but still
// needs a legal, unique Ada name.
func paramAdaName(p *ir.Param, i int) string {
	if p.Name == "" || p.Name == "_" {
		return fmt.Sprintf("Gada_Param_%d", i+1)
	}
	return adaIdent(p.Name)
}

// outParamType is the Ada type of an out-parameter result.
func (e *emitter) outParamType(t ir.Type) (string, error) {
	if _, isStr := t.(*ir.StringType); isStr {
		e.needsUnbounded = true
		return "Ada.Strings.Unbounded.Unbounded_String", nil
	}
	return e.typeName(t)
}

// outResultParams renders fn's results as trailing out parameters.
func (e *emitter) outResultParams(fn *ir.Function) ([]string, error) {
	out := make([]string, 0, len(fn.Results))
	for i, r := range fn.Results {
		t, err := e.outParamType(r.Type)
		if err != nil {
			return nil, err
		}
		out = append(out, adaIdent(resultGoName(fn, i))+" : out "+t)
	}
	return out, nil
}

// recordResults registers fn's named results as locals (both lowerings)
// and the out parameters of a multi-result function, so body emission
// types and renders them like any other variable.
func (e *emitter) recordResults(fn *ir.Function) {
	multi := isMultiResult(fn)
	for i, r := range fn.Results {
		named := r.Name != "" && r.Name != "_"
		if !named && !multi {
			continue
		}
		name := resultGoName(fn, i)
		e.localTypes[name] = r.Type
		e.noteErrorType(r.Type)
		if _, isStr := r.Type.(*ir.StringType); isStr {
			e.unboundedStrings[name] = true
			e.needsUnbounded = true
		} else {
			delete(e.unboundedStrings, name)
		}
	}
	e.recordResultAliases(fn)
}

// goZero renders the Go zero value of t as an Ada expression, for the
// places where Ada would otherwise leave an object holding something
// else: a named result (an `out` parameter or a function-local), and a
// `var x T` of a record type. "" with a nil error means t has no zero
// to write (the caller keeps the object as is).
//
// Every by-copy `out` parameter of a type with default-initialised
// parts (slices, maps, channels, access types) starts with the
// caller's actual copied in (RM 6.4.1(12-15)), a by-reference one
// (records GNAT passes by reference, Unbounded_String) *is* the
// caller's object, and a scalar or record without component defaults
// starts uninitialised; none of those is Go's zero, so each needs an
// explicit assignment.
func (e *emitter) goZero(t ir.Type) (string, error) {
	switch t := t.(type) {
	case *ir.IntType, *ir.BoolType, *ir.Float64Type:
		return zeroLiteralOf(t), nil
	case *ir.StringType:
		return "Ada.Strings.Unbounded.Null_Unbounded_String", nil
	case *ir.ErrorType, *ir.PointerType:
		return "null", nil
	case *ir.ByteType:
		return "Character'Val (0)", nil
	case *ir.SliceType:
		if v := vectorEmptyInit(t); v != "" {
			return v, nil
		}
		pkg, err := slicePkgFor(t.Elem)
		if err != nil {
			return "", err
		}
		return pkg + ".Empty", nil
	case *ir.MapType:
		// A deferred-allocation map (no backing store) is Go's nil
		// map: len 0, lookups miss.
		pkg, err := mapPkgFor(t)
		if err != nil {
			return "", err
		}
		return pkg + ".Make_Map (0)", nil
	case *ir.ChanType:
		pkg, err := e.chanPkgForT(t.Elem)
		if err != nil {
			return "", err
		}
		return pkg + ".No_Channel", nil
	case *ir.NamedType:
		if st, ok := e.structByName[t.Name]; ok {
			return e.structZeroLit(adaIdent(t.Name), st)
		}
		if t.Name == "Duration" {
			if _, ok := e.stdlibValueType(t.Name); ok {
				return "0", nil
			}
		}
	}
	return "", nil
}

// resultZero is goZero for a function result. A named result must
// start at its zero value (Go code reads it before any `return`), so a
// type with no renderable zero is rejected for named results instead of
// leaving garbage or the caller's value in it. An unnamed result is
// written by every `return`, so its zero is best effort.
func (e *emitter) resultZero(fn *ir.Function, i int) (string, bool) {
	r := fn.Results[i]
	z, err := e.goZero(r.Type)
	named := r.Name != "" && r.Name != "_"
	if !named {
		return z, true
	}
	if err == nil && z == "" {
		err = fmt.Errorf("no Go zero value can be written for this type")
	}
	if err != nil {
		e.fail(fmt.Errorf("emit: named result %q of %s: %w", r.Name, fn.Name, err))
		return "", false
	}
	return z, true
}

// emitNamedSingleResultDecl declares a single-result function's named
// result as a zero-initialised local (declarative region).
func (e *emitter) emitNamedSingleResultDecl(fn *ir.Function) {
	if isMultiResult(fn) || len(fn.Results) != 1 || !hasNamedResults(fn) {
		return
	}
	r := fn.Results[0]
	typ, err := e.outParamType(r.Type)
	if err != nil {
		e.fail(err)
		return
	}
	z, ok := e.resultZero(fn, 0)
	if !ok {
		return
	}
	e.println(adaIdent(r.Name) + " : " + typ + " := " + z + ";")
}

// emitResultZeroInits writes the zero-value assignments to a
// multi-result function's out parameters at the top of its body.
// Reports whether it emitted anything.
func (e *emitter) emitResultZeroInits(fn *ir.Function) bool {
	if !isMultiResult(fn) {
		return false
	}
	emitted := false
	for i := range fn.Results {
		z, ok := e.resultZero(fn, i)
		if !ok {
			return emitted
		}
		if z != "" {
			e.println(adaIdent(resultGoName(fn, i)) + " := " + z + ";")
			emitted = true
		}
	}
	return emitted
}

// isByCopyScalar reports whether t lowers to an Ada elementary type
// that is always passed by copy, so an `out` actual of that type can
// never alias another operand of the call.
func isByCopyScalar(t ir.Type) bool {
	switch t.(type) {
	case *ir.IntType, *ir.BoolType, *ir.Float64Type, *ir.ByteType, *ir.ErrorType:
		return true
	}
	return false
}

// outActualAliases reports whether passing the variable name straight
// as an `out` actual of c could alias something c reads: an object of
// a record/controlled/vector type may be passed by reference, and the
// callee zeroes its named results on entry (and assigns them one by
// one), so a target that c's arguments mention (`v, ok = f(v)`) or a
// package variable (which the callee may read directly) must receive
// its value through a temp after the call instead.
func (e *emitter) outActualAliases(name string, t ir.Type, c *ir.Call) bool {
	if t != nil && isByCopyScalar(t) {
		return false
	}
	if _, global := e.globalTypes[name]; global {
		return true
	}
	mentions := func(x ir.Expr) bool {
		id, ok := x.(*ir.Ident)
		return ok && strings.EqualFold(id.Name, name)
	}
	for _, a := range c.Args {
		if exprAny(a, mentions) {
			return true
		}
	}
	if sel, ok := c.Fun.(*ir.Selector); ok && exprAny(sel.X, mentions) {
		return true
	}
	return false
}

// assignResult renders `Out := value;` for a result out parameter
// whose Go-side value expression is already rendered as Ada.
func (e *emitter) assignResult(fn *ir.Function, i int, value string) {
	if _, isStr := fn.Results[i].Type.(*ir.StringType); isStr {
		value = "Ada.Strings.Unbounded.To_Unbounded_String (" + value + ")"
	}
	e.println(adaIdent(e.resultRef(fn, i)) + " := " + value + ";")
}

// emitMultiReturn lowers a `return` inside a multi-result function.
//
//	return              ->  return;                       (named results keep their values)
//	return f()          ->  F (Args, R1, R2); return;     (f's results go straight to ours)
//	return a, b         ->  R1 := A; R2 := B; return;
//
// When the function has named results, `return b, a` may read the very
// results it overwrites, and Go evaluates every operand first: the
// operands go through constants of a declare block before any result
// is assigned.
func (e *emitter) emitMultiReturn(fn *ir.Function, r *ir.Return) {
	n := len(fn.Results)
	switch {
	case len(r.Results) == 0:
	case len(r.Results) == 1:
		c, ok := r.Results[0].(*ir.Call)
		if !ok || len(c.ResultTypes) != n {
			e.fail(fmt.Errorf("emit: return in %s: one operand for %d results must be a call returning %d values", fn.Name, n, n))
			return
		}
		outs := make([]string, n)
		aliased := false
		for i := range outs {
			outs[i] = adaIdent(e.resultRef(fn, i))
			if e.outActualAliases(resultGoName(fn, i), fn.Results[i].Type, c) {
				aliased = true
			}
		}
		if !aliased {
			e.emitOutCallStmt(c, outs)
			break
		}
		// `return f(q)` with q one of our (by-reference) results:
		// f's results land in temps, then become ours.
		e.println("declare")
		e.indent++
		temps := make([]string, n)
		for i := range temps {
			tp, ok := e.declareTemp("Out", fn.Results[i].Type, "")
			if !ok {
				return
			}
			temps[i] = adaIdent(tp.goName)
		}
		e.indent--
		e.println("begin")
		e.indent++
		e.emitOutCallStmt(c, temps)
		for i, t := range temps {
			e.println(outs[i] + " := " + t + ";")
		}
		e.indent--
		e.println("end;")
	case len(r.Results) != n:
		e.fail(fmt.Errorf("emit: return in %s: %d operands for %d results", fn.Name, len(r.Results), n))
		return
	case !hasNamedResults(fn):
		for i, x := range r.Results {
			e.assignResult(fn, i, e.emitExpr(x))
		}
	default:
		e.println("declare")
		e.indent++
		temps := make([]string, n)
		for i, x := range r.Results {
			typ, err := e.typeName(fn.Results[i].Type)
			if err != nil {
				e.fail(err)
				return
			}
			temps[i] = fmt.Sprintf("Gada_Ret_%d", i+1)
			e.println(temps[i] + " : constant " + typ + " := " + e.emitExpr(x) + ";")
		}
		e.indent--
		e.println("begin")
		e.indent++
		for i, t := range temps {
			e.assignResult(fn, i, t)
		}
		e.indent--
		e.println("end;")
	}
	if e.curPanicFrame && !hasNamedResults(fn) {
		// The results are complete: a deferred call that panics now
		// and is recovered leaves them as returned (anyval.go).
		e.println(resultReturned + " := True;")
	}
	e.println("return;")
}

// isRedeclared reports whether a's i-th target re-assigns an existing
// variable instead of declaring one.
func isRedeclared(a *ir.Assign, i int) bool {
	return i < len(a.Redeclared) && a.Redeclared[i]
}

// isMultiCallAssign reports whether a is `x, y, … (:)= f()` with f
// returning exactly len(a.LHS) ≥ 2 values.
func isMultiCallAssign(a *ir.Assign) (*ir.Call, bool) {
	if len(a.LHS) < 2 || len(a.RHS) != 1 {
		return nil, false
	}
	c, ok := a.RHS[0].(*ir.Call)
	if !ok || len(c.ResultTypes) != len(a.LHS) {
		return nil, false
	}
	return c, true
}

// splitParallel splits the parallel `x, y := a, b` (or `=`) into one
// single-target assignment per pair.
func splitParallel(a *ir.Assign) []*ir.Assign {
	out := make([]*ir.Assign, len(a.LHS))
	for i := range a.LHS {
		s := &ir.Assign{LHS: []ir.Expr{a.LHS[i]}, RHS: []ir.Expr{a.RHS[i]}, Define: a.Define}
		if i < len(a.Types) {
			s.Types = []ir.Type{a.Types[i]}
		}
		if isRedeclared(a, i) {
			s.Redeclared = []bool{true}
		}
		out[i] = s
	}
	return out
}

// isParallel reports whether a assigns two or more values pairwise.
func isParallel(a *ir.Assign) bool {
	return len(a.LHS) > 1 && len(a.LHS) == len(a.RHS)
}

// emitParallelDefine lowers `x, y := a, b` in a declarative region.
// The new names are not in scope in the RHS, so declaring them one by
// one in order evaluates every operand before it could be observed —
// unless a target re-assigns an existing variable that a later operand
// reads; that shape is rejected rather than miscompiled.
func (e *emitter) emitParallelDefine(a *ir.Assign) {
	for i := range a.LHS {
		if isRedeclared(a, i) {
			e.fail(fmt.Errorf("emit: parallel := that re-assigns an existing variable is not supported; split it or use `=`"))
			return
		}
	}
	for _, s := range splitParallel(a) {
		if id, ok := s.LHS[0].(*ir.Ident); ok && id.Name == "_" {
			e.emitBlankDecl(s)
			continue
		}
		e.emitVarDecl(s)
	}
}

// emitBlankDecl evaluates the operand of a `_` target of a parallel
// define into a throw-away constant in the declarative region.
func (e *emitter) emitBlankDecl(a *ir.Assign) {
	if _, isIdent := a.RHS[0].(*ir.Ident); isIdent {
		return
	}
	t := e.rhsIRType(a.RHS[0])
	if t == nil {
		e.fail(fmt.Errorf("emit: `_` target: the type of its operand is unknown"))
		return
	}
	typ, err := e.typeName(t)
	if err != nil {
		e.fail(err)
		return
	}
	e.discardSeq++
	name := fmt.Sprintf("Gada_Discard_%d", e.discardSeq)
	decl := func() {
		e.println(name + " : constant " + typ + " := " + e.emitExpr(a.RHS[0]) + ";")
		e.println("pragma Unreferenced (" + name + ");")
	}
	if len(e.pending) == 0 {
		decl()
		return
	}
	// Evaluate it after the body statements queued before it.
	e.pending = append(e.pending, func() {
		e.println("declare")
		e.indent++
		decl()
		e.indent--
		e.println("begin")
		e.indent++
		e.println("null;")
		e.indent--
		e.println("end;")
	})
}

// temp is a block-local Ada object standing in for one value.
type temp struct {
	goName string // registered in localTypes so emitExpr renders it
	typ    ir.Type
}

// declareTemp writes the declaration of a fresh temp of type t (an
// Unbounded_String for strings, like every string variable) and
// registers it. prefix names the kind ("Fwd", "Par", "Out").
func (e *emitter) declareTemp(prefix string, t ir.Type, init string) (temp, bool) {
	e.discardSeq++
	tp := temp{goName: hiddenGo(prefix, e.discardSeq), typ: t}
	name := adaIdent(tp.goName)
	if _, isStr := t.(*ir.StringType); isStr {
		e.unboundedStrings[tp.goName] = true
		e.needsUnbounded = true
		if init == "" {
			init = `""`
		}
		e.println(name + " : Ada.Strings.Unbounded.Unbounded_String := Ada.Strings.Unbounded.To_Unbounded_String (" + init + ");")
		e.localTypes[tp.goName] = t
		return tp, true
	}
	typ, err := e.typeName(t)
	if err != nil {
		e.fail(err)
		return tp, false
	}
	decl := name + " : " + typ
	if init != "" {
		decl += " := " + init
	} else if di := declInit(t); di != "" {
		decl += " := " + di
	}
	e.println(decl + ";")
	e.localTypes[tp.goName] = t
	return tp, true
}

// emitMultiCallAssign lowers the plain `x, err = f()`. Plain-identifier
// targets are passed straight as out actuals when that cannot alias
// (outActualAliases); a `_` target gets a Discard local, and any other
// target (`a[i], err = f()`, or `v, ok = f(v)` with v a record) receives
// its value through a temp assigned after the call. Go evaluates the
// index operands of the targets before the call and assigns left to
// right, so a target's operands are captured in temps first too
// (`i, a[i] = f()` stores into the old a[i]).
func (e *emitter) emitMultiCallAssign(a *ir.Assign, c *ir.Call) {
	direct := func(i int) bool {
		id, ok := a.LHS[i].(*ir.Ident)
		return ok && id.Name != "_" && !e.outActualAliases(id.Name, e.localTypes[id.Name], c)
	}
	allDirect := true
	for i := range a.LHS {
		allDirect = allDirect && direct(i)
	}
	if allDirect {
		outs := make([]string, len(a.LHS))
		for i, l := range a.LHS {
			outs[i] = adaIdent(l.(*ir.Ident).Name)
		}
		if e.emitIOReadAllBody(c, outs) {
			return
		}
		e.emitOutCallStmt(c, outs)
		return
	}
	e.println("declare")
	e.indent++
	targets, ok := e.captureTargets(a.LHS)
	if !ok {
		return
	}
	outs := make([]string, len(a.LHS))
	var after []*ir.Assign
	for i, l := range targets {
		if direct(i) {
			outs[i] = adaIdent(l.(*ir.Ident).Name)
			continue
		}
		t := c.ResultTypes[i]
		if t == nil {
			e.fail(fmt.Errorf("emit: multi-value assignment: unknown result type"))
			return
		}
		tp, ok := e.declareTemp("Out", t, "")
		if !ok {
			return
		}
		outs[i] = adaIdent(tp.goName)
		if id, ok := l.(*ir.Ident); ok && id.Name == "_" {
			continue
		}
		after = append(after, &ir.Assign{LHS: []ir.Expr{l}, RHS: []ir.Expr{&ir.Ident{Name: tp.goName}}})
	}
	e.indent--
	e.println("begin")
	e.indent++
	e.emitOutCallStmt(c, outs)
	for _, s := range after {
		e.emitAssign(s)
	}
	e.indent--
	e.println("end;")
}

// emitParallelAssign lowers the plain `x, y = a, b`: Go evaluates every
// operand (and the index operands of the targets) before assigning, so
// the operands go through block-local temps first.
func (e *emitter) emitParallelAssign(a *ir.Assign) {
	e.println("declare")
	e.indent++
	targets, ok := e.captureTargets(a.LHS)
	if !ok {
		return
	}
	var after []*ir.Assign
	for i, x := range a.RHS {
		if id, ok := a.LHS[i].(*ir.Ident); ok && id.Name == "_" {
			if _, isIdent := x.(*ir.Ident); isIdent {
				continue // nothing to evaluate
			}
		}
		var t ir.Type
		if i < len(a.Types) {
			t = a.Types[i]
		}
		if t == nil {
			t = e.rhsIRType(x)
		}
		if t == nil {
			if id, ok := a.LHS[i].(*ir.Ident); ok {
				t = e.localTypes[id.Name]
			}
		}
		if t == nil {
			e.fail(fmt.Errorf("emit: parallel assignment: the type of operand %d is unknown", i+1))
			return
		}
		tp, ok := e.declareTemp("Par", t, e.emitExpr(x))
		if !ok {
			return
		}
		if id, ok := a.LHS[i].(*ir.Ident); ok && id.Name == "_" {
			continue
		}
		after = append(after, &ir.Assign{LHS: []ir.Expr{targets[i]}, RHS: []ir.Expr{&ir.Ident{Name: tp.goName}}})
	}
	e.indent--
	e.println("begin")
	e.indent++
	if len(after) == 0 {
		e.println("null;")
	}
	for _, s := range after {
		e.emitAssign(s)
	}
	e.indent--
	e.println("end;")
}

// emitDiscardedMultiCall lowers a statement-position call whose (two or
// more) results Go discards: `f()` -> a block of Discard locals passed
// as the out actuals.
func (e *emitter) emitDiscardedMultiCall(c *ir.Call) {
	e.println("declare")
	e.indent++
	outs := make([]string, len(c.ResultTypes))
	for i, t := range c.ResultTypes {
		if t == nil {
			e.fail(fmt.Errorf("emit: discarded multi-value call: unknown result type"))
			return
		}
		tp, ok := e.declareTemp("Out", t, "")
		if !ok {
			return
		}
		outs[i] = adaIdent(tp.goName)
	}
	e.indent--
	e.println("begin")
	e.indent++
	e.emitOutCallStmt(c, outs)
	e.indent--
	e.println("end;")
}

// --- multi-value forwarding g(f()) -----------------------------------------
//
// Go lets the results of a multi-value call be the whole argument list
// of another call: `g(f())`, `fmt.Println(f())`. A procedure call has no
// expression form, so the statement holding the forward is wrapped in a
// block that runs f first into temps:
//
//	declare
//	   Gada_Fwd_1 : Integer;
//	   Gada_Fwd_2 : Integer;
//	begin
//	   F (Gada_Fwd_1, Gada_Fwd_2);
//	   <the statement, with F (…) rendered as "Gada_Fwd_1, Gada_Fwd_2">
//	end;
//
// Only statement heads are hoisted (assignments, calls, returns, an if
// condition, a channel send); a forward in a loop condition, which would
// have to re-run each iteration, is rejected. f runs before the other
// operands of the statement: Ada leaves operand evaluation order
// unspecified anyway (docs/imperfections.md).

// forwardedCall returns the multi-value call that is c's sole argument.
func forwardedCall(c *ir.Call) (*ir.Call, bool) {
	if len(c.Args) != 1 {
		return nil, false
	}
	inner, ok := c.Args[0].(*ir.Call)
	if !ok || len(inner.ResultTypes) < 2 {
		return nil, false
	}
	return inner, true
}

// collectForwards appends, in evaluation (post-)order, every multi-value
// call under x that is forwarded as another call's whole argument list.
func collectForwards(x ir.Expr, out *[]*ir.Call) {
	switch x := x.(type) {
	case *ir.Call:
		collectForwards(x.Fun, out)
		for _, a := range x.Args {
			collectForwards(a, out)
		}
		if inner, ok := forwardedCall(x); ok {
			*out = append(*out, inner)
		}
	case *ir.BinOp:
		collectForwards(x.X, out)
		collectForwards(x.Y, out)
	case *ir.UnaryOp:
		collectForwards(x.X, out)
	case *ir.Convert:
		collectForwards(x.X, out)
	case *ir.Selector:
		collectForwards(x.X, out)
	case *ir.IndexExpr:
		collectForwards(x.X, out)
		collectForwards(x.Index, out)
	case *ir.SliceExpr:
		collectForwards(x.X, out)
		collectForwards(x.Low, out)
		collectForwards(x.High, out)
	case *ir.SliceLit:
		for _, el := range x.Elems {
			collectForwards(el, out)
		}
	case *ir.MapLit:
		for _, en := range x.Entries {
			collectForwards(en.Key, out)
			collectForwards(en.Value, out)
		}
	case *ir.StructLit:
		for _, fv := range x.Fields {
			collectForwards(fv.Value, out)
		}
	case *ir.BuiltinCall:
		for _, a := range x.Args {
			collectForwards(a, out)
		}
	case *ir.TypeAssert:
		collectForwards(x.X, out)
	case *ir.MakeChan:
		collectForwards(x.Capacity, out)
	case *ir.MakeSlice:
		collectForwards(x.Len, out)
	case *ir.ChanRecv:
		collectForwards(x.Chan, out)
	}
}

// stmtForwards returns the forwarded multi-value calls in the head of s
// (not in nested statement bodies).
func stmtForwards(s ir.Stmt) []*ir.Call {
	var out []*ir.Call
	var exprs []ir.Expr
	switch s := s.(type) {
	case *ir.Assign:
		exprs = append(append(exprs, s.LHS...), s.RHS...)
	case *ir.Call:
		exprs = []ir.Expr{s}
	case *ir.ExprStmt:
		exprs = []ir.Expr{s.X}
	case *ir.Return:
		exprs = s.Results
	case *ir.If:
		if s.Init == nil {
			exprs = []ir.Expr{s.Cond}
		}
	case *ir.ChanSend:
		exprs = []ir.Expr{s.Chan, s.Value}
	case *ir.BuiltinCall:
		exprs = s.Args
	}
	for _, x := range exprs {
		collectForwards(x, &out)
	}
	return out
}

// unhoisted filters fwds down to the calls not already hoisted by an
// enclosing statement (emitWithForwards re-enters emitStmt).
func (e *emitter) unhoisted(fwds []*ir.Call) []*ir.Call {
	var out []*ir.Call
	for _, c := range fwds {
		if _, done := e.forwards[c]; !done {
			out = append(out, c)
		}
	}
	return out
}

// emitWithForwards wraps body in the block that pre-computes fwds.
func (e *emitter) emitWithForwards(fwds []*ir.Call, body func()) {
	e.println("declare")
	e.indent++
	outs := make([][]string, len(fwds))
	for k, c := range fwds {
		for _, t := range c.ResultTypes {
			if t == nil {
				e.fail(fmt.Errorf("emit: forwarded multi-value call: unknown result type"))
				return
			}
			tp, ok := e.declareTemp("Fwd", t, "")
			if !ok {
				return
			}
			outs[k] = append(outs[k], tp.goName)
		}
	}
	e.indent--
	e.println("begin")
	e.indent++
	for k, c := range fwds {
		ada := make([]string, len(outs[k]))
		for i, n := range outs[k] {
			ada[i] = adaIdent(n)
		}
		e.emitOutCallStmt(c, ada)
		e.forwards[c] = outs[k]
	}
	body()
	for _, c := range fwds {
		delete(e.forwards, c)
	}
	e.indent--
	e.println("end;")
}

// forwardedArgs expands a call's argument list when it is a hoisted
// forward: the temps holding the inner call's results, one per value.
func (e *emitter) forwardedArgs(args []ir.Expr) []ir.Expr {
	if len(args) != 1 {
		return args
	}
	c, ok := args[0].(*ir.Call)
	if !ok {
		return args
	}
	names, ok := e.forwards[c]
	if !ok {
		return args
	}
	out := make([]ir.Expr, len(names))
	for i, n := range names {
		out[i] = &ir.Ident{Name: n}
	}
	return out
}

// renderForward renders a hoisted forwarded call as the comma-separated
// temps that replace it in its enclosing argument list.
func (e *emitter) renderForward(c *ir.Call) (string, bool) {
	names, ok := e.forwards[c]
	if !ok {
		return "", false
	}
	parts := make([]string, len(names))
	for i, n := range names {
		parts[i] = e.emitExpr(&ir.Ident{Name: n})
	}
	return strings.Join(parts, ", "), true
}

// --- left-hand operands of tuple assignments ---------------------------
//
// Go assigns a tuple in two phases (spec, "Assignment statements"): the
// index operands on the left and every right operand are evaluated
// first, then the stores happen left to right. A store `a[i]` after an
// earlier target re-assigned i must still use the old i — and the same
// holds when the earlier target is a field or an element (`p.X,
// ps[p.X] = 1, 7`, `a[0], a[a[0]] = 5, 9`). So every index operand on
// the left that is not a literal is evaluated into a temp in the
// statement's declare block before anything is stored.

// captureTargets returns lhs with every non-literal index operand
// replaced by a temp declared at the current indent (the caller's
// declarative region). A target whose base slice/map is itself
// re-assigned by the same statement (`a, a[0] = b, 1`) would need the
// old container captured by reference; that shape is rejected.
func (e *emitter) captureTargets(lhs []ir.Expr) ([]ir.Expr, bool) {
	reassigned := map[string]bool{} // plain-identifier targets
	roots := map[string]bool{}      // the variable every target stores into
	for _, l := range lhs {
		if id, ok := l.(*ir.Ident); ok && id.Name != "_" {
			reassigned[strings.ToLower(id.Name)] = true
		}
		if r := targetRoot(l); r != "" && r != "_" {
			roots[strings.ToLower(r)] = true
		}
	}
	// unstable reports whether an index operand may observe one of the
	// statement's stores (or has side effects); such an operand must be
	// captured, and when its type is unknown the target is rejected.
	unstable := func(x ir.Expr) bool {
		return exprAny(x, func(y ir.Expr) bool {
			switch y := y.(type) {
			case *ir.Ident:
				return roots[strings.ToLower(y.Name)]
			case *ir.Call:
				return true
			}
			return false
		})
	}
	out := make([]ir.Expr, len(lhs))
	for i, l := range lhs {
		x, ok := e.captureOperands(l, reassigned, unstable)
		if !ok {
			return nil, false
		}
		out[i] = x
	}
	return out, true
}

// targetRoot is the variable an assignment target stores into: x for
// `x`, `x.F`, `x[i]`, `x[i].F[j]`; "" for anything else.
func targetRoot(x ir.Expr) string {
	for {
		switch y := x.(type) {
		case *ir.Ident:
			return y.Name
		case *ir.Selector:
			x = y.X
		case *ir.IndexExpr:
			x = y.X
		default:
			return ""
		}
	}
}

// indexKeyType is the type of an index operand of base[...]: the key
// type of a map, int for a slice; nil when base's type is unknown.
func (e *emitter) indexKeyType(base ir.Expr) ir.Type {
	if id, isID := base.(*ir.Ident); isID {
		if mt, isMap := e.localTypes[id.Name].(*ir.MapType); isMap {
			return mt.Key
		}
	}
	if _, isSlice := e.sliceElemForExpr(base); isSlice {
		return &ir.IntType{}
	}
	return nil
}

// captureOperands rewrites one target (see captureTargets).
func (e *emitter) captureOperands(x ir.Expr, reassigned map[string]bool, unstable func(ir.Expr) bool) (ir.Expr, bool) {
	switch x := x.(type) {
	case *ir.IndexExpr:
		if id, ok := x.X.(*ir.Ident); ok && reassigned[strings.ToLower(id.Name)] {
			e.fail(fmt.Errorf("emit: a tuple assignment that both re-assigns %s and stores into an element of it is not supported; split the statement", id.Name))
			return nil, false
		}
		base, ok := e.captureOperands(x.X, reassigned, unstable)
		if !ok {
			return nil, false
		}
		idx := x.Index
		if _, isLit := idx.(*ir.Lit); !isLit {
			kt := e.indexKeyType(x.X)
			switch {
			case kt != nil:
				tp, ok := e.declareTemp("Idx", kt, e.emitExpr(idx))
				if !ok {
					return nil, false
				}
				idx = &ir.Ident{Name: tp.goName}
			case unstable(idx):
				e.fail(fmt.Errorf("emit: tuple assignment: cannot type the index operand of a target whose container is not a named slice or map"))
				return nil, false
			}
		}
		if base == x.X && idx == x.Index {
			return x, true
		}
		return &ir.IndexExpr{X: base, Index: idx}, true
	case *ir.Selector:
		base, ok := e.captureOperands(x.X, reassigned, unstable)
		if !ok {
			return nil, false
		}
		if base == x.X {
			return x, true
		}
		return &ir.Selector{X: base, Sel: x.Sel}, true
	}
	return x, true
}
