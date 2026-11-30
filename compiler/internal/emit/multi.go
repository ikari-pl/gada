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
// a local returned by a bare `return`. (A deferred write to it after
// the return value is computed would be lost; that needs a deferred
// closure, which the closures item brings, and is tracked there.)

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
	return fmt.Sprintf("gada_Result_%d", i+1)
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
}

// resultZero is the explicit Go zero value assigned to a result before
// the body runs, or "" when the Ada object default-initialises (records,
// slices, maps). Scalars and access types need it: an out parameter of
// a scalar type is uninitialised, and one of an access type carries the
// caller's actual in.
func resultZero(t ir.Type) string {
	switch t.(type) {
	case *ir.IntType, *ir.BoolType, *ir.Float64Type:
		return zeroLiteralOf(t)
	case *ir.StringType:
		return "Ada.Strings.Unbounded.Null_Unbounded_String"
	case *ir.ErrorType:
		return "null"
	case *ir.ByteType:
		return "Character'Val (0)"
	}
	return ""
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
	decl := adaIdent(r.Name) + " : " + typ
	if z := resultZero(r.Type); z != "" {
		decl += " := " + z
	} else if init := declInit(r.Type); init != "" {
		decl += " := " + init
	}
	e.println(decl + ";")
}

// emitResultZeroInits writes the zero-value assignments to a
// multi-result function's out parameters at the top of its body.
// Reports whether it emitted anything.
func (e *emitter) emitResultZeroInits(fn *ir.Function) bool {
	if !isMultiResult(fn) {
		return false
	}
	emitted := false
	for i, r := range fn.Results {
		if z := resultZero(r.Type); z != "" {
			e.println(adaIdent(resultGoName(fn, i)) + " := " + z + ";")
			emitted = true
		}
	}
	return emitted
}

// assignResult renders `Out := value;` for a result out parameter
// whose Go-side value expression is already rendered as Ada.
func (e *emitter) assignResult(fn *ir.Function, i int, value string) {
	if _, isStr := fn.Results[i].Type.(*ir.StringType); isStr {
		value = "Ada.Strings.Unbounded.To_Unbounded_String (" + value + ")"
	}
	e.println(adaIdent(resultGoName(fn, i)) + " := " + value + ";")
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
		for i := range outs {
			outs[i] = adaIdent(resultGoName(fn, i))
		}
		e.emitOutCallStmt(c, outs)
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
	name := fmt.Sprintf("Discard_%d", e.discardSeq)
	e.println(name + " : constant " + typ + " := " + e.emitExpr(a.RHS[0]) + ";")
	e.println("pragma Unreferenced (" + name + ");")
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
	tp := temp{goName: fmt.Sprintf("gada_%s_%d", prefix, e.discardSeq), typ: t}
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
// targets are passed straight as out actuals; a `_` target gets a
// Discard local, and any other target (`a[i], err = f()`) receives its
// value through a temp assigned after the call, since an out actual
// must be a variable.
func (e *emitter) emitMultiCallAssign(a *ir.Assign, c *ir.Call) {
	direct := true
	for _, l := range a.LHS {
		if id, ok := l.(*ir.Ident); !ok || id.Name == "_" {
			direct = false
		}
	}
	if direct {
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
	outs := make([]string, len(a.LHS))
	var after []*ir.Assign
	for i, l := range a.LHS {
		if id, ok := l.(*ir.Ident); ok && id.Name != "_" {
			outs[i] = adaIdent(id.Name)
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
		after = append(after, &ir.Assign{LHS: []ir.Expr{a.LHS[i]}, RHS: []ir.Expr{&ir.Ident{Name: tp.goName}}})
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
