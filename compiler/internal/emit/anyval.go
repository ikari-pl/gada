package emit

// Go's `any` values and the panic/recover frame protocol.
//
// The value of a panic is a Go `any` (Gada.Std.Any_Values.Any_Value):
// panic(v) boxes v (the translator wraps the argument in a Convert to
// AnyType), recover() returns one, and `any` operands compare, print and
// type-assert through Gada.Std.Any_Values. The per-program
// Gada.Core.Panic instance, Panic_Of_Any, is instantiated over it.
//
// Frames. A function whose body has deferred calls, in a program that
// can panic, follows Gada.Core.Panic's frame protocol:
//
//	function F return T is
//	   Gada_Recover_Token  : constant Natural := Panic_Of_Any.Take_Recover_Token;  -- F calls recover()
//	   Gada_Panic_Base     : constant Natural := Panic_Of_Any.Depth;
//	   Gada_Defer_Panicked : Boolean := False;
//	begin
//	   declare
//	      procedure Gada_Defer_Closure_1 is
//	      begin
//	         if Gada_Defer_Armed_1 then
//	            Panic_Of_Any.Arm_Recover (Gada_Panic_Base);  -- callee calls recover()
//	            Rescue;
//	            Panic_Of_Any.Disarm_Recover;
//	         end if;
//	      exception
//	         when E : others =>
//	            Panic_Of_Any.Deferred_Raise (E, Gada_Panic_Base, Gada_Defer_Panicked);
//	            Panic_Of_Any.Disarm_Recover;  -- when armed above
//	            raise;
//	      end Gada_Defer_Closure_1;
//	      Gada_Defer_1 : Gada.Core.Defer.Defer_Block (...);
//	   begin
//	      <body>
//	   exception
//	      when E : others =>
//	         Panic_Of_Any.Capture (E);   -- a runtime error becomes a panic
//	         raise;
//	   end;
//	exception
//	   when E : others =>
//	      Panic_Of_Any.Settle (E, Gada_Panic_Base, Gada_Defer_Panicked);
//	      return <zero>;               -- recovered: return normally
//	end F;
//
// recover() is `Panic_Of_Any.Recover (Gada_Recover_Token)`: only a
// function called directly by a deferred-call closure while its frame
// unwinds a panic receives an armed token, which is Go's rule that
// recover() stops a panic only when called directly by a deferred
// function running because of it. A panic escaping a deferred call
// leaves Finalize as Program_Error (RM 7.6.1); Deferred_Raise recorded
// it first, so Settle (or main's Main_Exit) treats it as that Go panic.

import (
	"fmt"

	"github.com/gada-lang/gada/compiler/internal/ir"
)

const (
	anyPkg   = "Gada.Std.Any_Values"
	panicPkg = "Panic_Of_Any"

	recoverArm     = "Gada_Recover_Token"
	resultSlot     = "Gada_Result"
	resultReturned = "Gada_Returned"
	panicBase      = "Gada_Panic_Base"
	deferPanicked  = "Gada_Defer_Panicked"
)

// isAnyExpr reports whether x is a Go `any` value: recover(), a value
// boxed to `any`, or a name whose type is `any`.
func (e *emitter) isAnyExpr(x ir.Expr) bool {
	switch x := x.(type) {
	case *ir.BuiltinCall:
		return x.Name == "recover"
	case *ir.Convert:
		_, ok := x.To.(*ir.AnyType)
		return ok
	case *ir.Ident:
		_, ok := e.localTypes[x.Name].(*ir.AnyType)
		return ok
	}
	return false
}

// emitAnyConvert boxes c.X (of Go type c.From) to `any`.
func (e *emitter) emitAnyConvert(c *ir.Convert) string {
	switch c.From.(type) {
	case *ir.IntType, *ir.ByteType, *ir.Float64Type, *ir.BoolType,
		*ir.StringType, *ir.ErrorType:
		return anyPkg + ".To_Any (" + e.typedOperand(c.X, c.From) + ")"
	case *ir.AnyType:
		return e.emitExpr(c.X)
	}
	what := "an unknown type"
	if c.From != nil {
		what = "a value of IR type " + c.From.NodeKind()
		if nt, ok := c.From.(*ir.NamedType); ok {
			what = "a value of type " + nt.Name
		}
	}
	e.fail(fmt.Errorf("emit: converting %s to `any` (a panic value or a comparison with one) is not supported yet: Gada.Std.Any_Values models the predeclared integer kinds, float64, bool, string and error (roadmap/09-language-completeness.md, panic(any)/recover() item)", what))
	return ""
}

// emitAnyCompare lowers `x == y` / `x != y` where an operand is `any`:
// against nil it is Is_Nil; otherwise both sides are `any` (the
// translator boxed the concrete one) and compare with Go's interface
// equality.
func (e *emitter) emitAnyCompare(b *ir.BinOp) string {
	neg := ""
	if b.Op == "!=" {
		neg = "not "
	}
	x, y := b.X, b.Y
	if isNilLit(x) {
		x, y = y, x
	}
	if isNilLit(y) {
		return neg + anyPkg + ".Is_Nil (" + e.emitExpr(x) + ")"
	}
	return neg + anyPkg + `."=" (` + e.emitAnyOperand(x) + ", " + e.emitAnyOperand(y) + ")"
}

// emitAnyOperand renders x as an `any`: as is when it is one, else
// boxed from its statically known type (IR built without type
// information carries no Convert; a literal or a typed local still
// tells the type). An operand of unknown type is a loud error.
func (e *emitter) emitAnyOperand(x ir.Expr) string {
	if e.isAnyExpr(x) {
		return e.emitExpr(x)
	}
	var t ir.Type
	if id, ok := x.(*ir.Ident); ok {
		t = e.localTypes[id.Name]
	} else if it, ok := inferRHSType(x); ok {
		t = it
	}
	if t == nil {
		e.fail(fmt.Errorf("emit: the type of an operand converted to `any` is unknown (needs type information)"))
		return ""
	}
	return e.emitAnyConvert(&ir.Convert{X: x, To: &ir.AnyType{}, From: t})
}

func isNilLit(x ir.Expr) bool {
	l, ok := x.(*ir.Lit)
	return ok && l.Kind == ir.LitNil
}

// isAnyComparison reports whether b compares `any` values.
func (e *emitter) isAnyComparison(b *ir.BinOp) bool {
	return (b.Op == "==" || b.Op == "!=") && (e.isAnyExpr(b.X) || e.isAnyExpr(b.Y))
}

// emitPanicStmt lowers panic(v): v is boxed to `any` already, except
// panic(nil), which Go (1.21+) turns into a runtime error.
func (e *emitter) emitPanicStmt(b *ir.BuiltinCall) {
	if len(b.Args) != 1 {
		e.fail(fmt.Errorf("emit: panic takes exactly 1 arg, got %d", len(b.Args)))
		return
	}
	var v string
	switch {
	case isNilLit(b.Args[0]):
		v = anyPkg + `.From_Runtime_Error ("runtime error: panic called with nil argument")`
	case e.mayBeNilInterface(b.Args[0]):
		// A nil error or `any` variable is panic(nil) too, decided at
		// run time.
		v = anyPkg + ".Panic_Value (" + e.emitAnyOperand(b.Args[0]) + ")"
	default:
		v = e.emitAnyOperand(b.Args[0])
	}
	if e.err != nil {
		return
	}
	e.println(panicPkg + ".Do_Panic (" + v + ");")
}

// mayBeNilInterface reports whether the panic operand x is an interface
// value (an `any` or an error) that can be nil at run time.
func (e *emitter) mayBeNilInterface(x ir.Expr) bool {
	if c, ok := x.(*ir.Convert); ok {
		switch c.From.(type) {
		case *ir.ErrorType, *ir.AnyType:
			return true
		}
		return false
	}
	if e.isAnyExpr(x) {
		return true
	}
	if id, ok := x.(*ir.Ident); ok {
		_, isErr := e.localTypes[id.Name].(*ir.ErrorType)
		return isErr
	}
	return false
}

// emitRecoverExpr is recover(): the in-flight panic's value when the
// current function holds Go's recover token, else nil.
func (e *emitter) emitRecoverExpr() string {
	if !e.curRecoverToken {
		// A recover() outside any function body that took the token
		// (cannot happen for emitted Go functions): Go's nil.
		return anyPkg + ".Nil_Value"
	}
	return panicPkg + ".Recover (" + recoverArm + ")"
}

// emitRecoverStmt is a bare `recover()` statement: recover and drop the
// value.
func (e *emitter) emitRecoverStmt() {
	e.println("declare")
	e.indent++
	e.println("Gada_Recovered : constant " + anyPkg + ".Any_Value := " + e.emitRecoverExpr() + ";")
	e.println("pragma Unreferenced (Gada_Recovered);")
	e.indent--
	e.println("begin")
	e.indent++
	e.println("null;")
	e.indent--
	e.println("end;")
}

// emitPanicInstantiation writes the per-program Gada.Core.Panic
// instance over Go's `any`.
func (e *emitter) emitPanicInstantiation() {
	e.println("package " + panicPkg + " is new Gada.Core.Panic")
	e.println("  (Payload_Type       => " + anyPkg + ".Any_Value,")
	e.println("   Default            => " + anyPkg + ".Nil_Value,")
	e.println("   Image              => " + anyPkg + ".Image,")
	e.println("   From_Runtime_Error => " + anyPkg + ".From_Runtime_Error);")
}

// emitFrameDecls writes the frame-protocol declarations at the top of
// a function's (or main's) declarative part: the recover token when
// the body calls recover(), the panic base and the deferred-panic flag
// when the function is a panic frame.
func (e *emitter) emitFrameDecls(takesToken, frame bool) {
	if takesToken {
		e.println(recoverArm + " : constant Natural := " + panicPkg + ".Take_Recover_Token;")
	}
	if frame {
		e.println(panicBase + " : constant Natural := " + panicPkg + ".Depth;")
		e.println(deferPanicked + " : Boolean := False;")
	}
}

// emitResultSlotDecl declares, in a panic frame with unnamed results,
// what a recovered panic returns: the value a completed `return` stored
// (single result, Gada_Result, starting at the zero value) or whether
// the return completed (out parameters, Gada_Returned). Go returns the
// zero value when the panic came before the return, and the returned
// values when a deferred call panicked after it.
func (e *emitter) emitResultSlotDecl(fn *ir.Function) {
	if hasNamedResults(fn) || len(fn.Results) == 0 {
		return
	}
	if isMultiResult(fn) {
		e.println(resultReturned + " : Boolean := False;")
		return
	}
	t := fn.Results[0].Type
	if _, isStr := t.(*ir.StringType); isStr {
		e.println(resultSlot + " : Ada.Strings.Unbounded.Unbounded_String;")
		return
	}
	name, err := e.typeName(t)
	if err != nil {
		e.fail(err)
		return
	}
	zero := zeroLiteralOf(t)
	if nt, ok := t.(*ir.NamedType); ok {
		if st, isStruct := e.structByName[nt.Name]; isStruct {
			if zero, err = e.structZeroLit(name, st); err != nil {
				e.fail(err)
				return
			}
		}
	}
	e.println(resultSlot + " : " + name + " := " + zero + ";")
}

// emitCaptureHandler closes the inner block of a panic frame: a runtime
// error raised by the body becomes a Go panic before the deferred calls
// run (so they can recover it).
func (e *emitter) emitCaptureHandler() {
	e.println("exception")
	e.indent++
	e.println("when E : others =>")
	e.indent++
	e.println(panicPkg + ".Capture (E);")
	e.println("raise;")
	e.indent -= 2
}

// emitFatalHandler closes a block whose Defer_Blocks are finalised after
// its handler, in a program without the panic protocol (in a panic
// frame Capture does this): Go's fatal error (a Storage_Error: a stack
// overflow) ends the program before any deferred call runs.
func (e *emitter) emitFatalHandler() {
	e.println("exception")
	e.indent++
	e.println("when E : Storage_Error =>")
	e.indent++
	e.println("Gada.Core.Process.Fatal (E);")
	e.println("raise;")
	e.indent -= 2
}

// calleeRecovers reports whether the deferred call d calls a function or
// method of this file that calls recover() directly, so its closure must
// arm Go's recover token for it.
func (e *emitter) calleeRecovers(d ir.Stmt) bool {
	c, ok := d.(*ir.Call)
	if !ok {
		return false
	}
	if recovers, isLit := litCalleeRecovers(c); isLit {
		return recovers
	}
	switch f := c.Fun.(type) {
	case *ir.Ident:
		return e.recoverFuncs[f.Name]
	case *ir.Selector:
		return e.recoverMethods[f.Sel]
	}
	return false
}

// collectRecoverFuncs records the file's functions and methods that call
// recover() directly.
func (e *emitter) collectRecoverFuncs() {
	e.recoverFuncs = map[string]bool{}
	e.recoverMethods = map[string]bool{}
	for _, d := range e.file.Decls {
		fn, ok := d.(*ir.Function)
		if !ok || !bodyCallsRecover(fn.Body) {
			continue
		}
		if fn.Receiver != nil {
			e.recoverMethods[fn.Name] = true
		} else {
			e.recoverFuncs[fn.Name] = true
		}
	}
}

// anyTarget is how a type assertion `x.(T)` on an `any` x reads T: the
// Gada.Std.Any_Values dynamic-type literal, the As_* getter, and T's Ada
// type.
type anyTarget struct {
	kind, getter, ada string
	unbounded         bool // T is string: a variable of it is Unbounded_String
}

// anyTargetFor maps an assertion / type-switch target type.
func (e *emitter) anyTargetFor(t ir.Type) (anyTarget, error) {
	var k string
	switch t := t.(type) {
	case *ir.IntType:
		k = intsName(t)
	case *ir.ByteType:
		return anyTarget{kind: anyPkg + ".Uint8_Type", getter: anyPkg + ".As_Byte", ada: "Character"}, nil
	case *ir.Float64Type:
		k = "Float64"
	case *ir.BoolType:
		k = "Bool"
	case *ir.StringType:
		return anyTarget{kind: anyPkg + ".String_Type", getter: anyPkg + ".As_String", ada: "String", unbounded: true}, nil
	case *ir.ErrorType:
		return anyTarget{kind: anyPkg + ".Error_Type", getter: anyPkg + ".As_Error", ada: "Gada.Std.Errors.Error_Access"}, nil
	default:
		what := "this type"
		if t != nil {
			what = t.NodeKind()
			if nt, ok := t.(*ir.NamedType); ok {
				what = nt.Name
			}
		}
		return anyTarget{}, fmt.Errorf("emit: type assertion on an `any` value to %s is not supported yet: the dynamic types Gada.Std.Any_Values models are the predeclared integer kinds, float64, bool, string and error", what)
	}
	ada, err := e.typeName(t)
	if err != nil {
		return anyTarget{}, err
	}
	return anyTarget{kind: anyPkg + "." + k + "_Type", getter: anyPkg + ".As_" + k, ada: ada}, nil
}

// emitAnyAssert is the single-value assertion `x.(T)` on an `any`:
// T's value, or Go's interface-conversion panic.
func (e *emitter) emitAnyAssert(a *ir.TypeAssert) string {
	tg, err := e.anyTargetFor(a.Type)
	if err != nil {
		e.fail(err)
		return ""
	}
	return tg.getter + " (" + e.emitExpr(a.X) + ")"
}

// emitAnyAssertDecl declares v and ok of `v, ok := x.(T)` on an `any`
// x and queues the guarded read (emitTypeAssertBlock).
func (e *emitter) emitAnyAssertDecl(v, ok string, ta *ir.TypeAssert) {
	tg, err := e.anyTargetFor(ta.Type)
	if err != nil {
		e.fail(err)
		return
	}
	if ok == "_" {
		e.fail(fmt.Errorf("emit: `v, _ := x.(T)` on an `any` is not supported yet (the ok result needs a name)"))
		return
	}
	if v == "_" {
		// `_, ok := x.(T)`: only the test.
		e.println(adaIdent(ok) + " : Boolean;")
		pa := pendingTypeAssert{OKName: ok, X: ta.X, any: &tg}
		e.pending = append(e.pending, func() { e.emitAnyAssertBlock(pa) })
		return
	}
	decl := adaIdent(v) + " : "
	switch {
	case tg.unbounded:
		e.unboundedStrings[v] = true
		e.needsUnbounded = true
		decl += "Ada.Strings.Unbounded.Unbounded_String"
	case tg.ada == "Gada.Std.Errors.Error_Access":
		decl += tg.ada + " := null"
	case tg.ada == "Character":
		decl += "Character := Character'Val (0)"
	default:
		decl += tg.ada + " := " + zeroLiteralOf(ta.Type)
	}
	e.println(decl + ";")
	e.println(adaIdent(ok) + " : Boolean;")
	pa := pendingTypeAssert{LHSName: v, OKName: ok, X: ta.X, any: &tg}
	e.pending = append(e.pending, func() { e.emitAnyAssertBlock(pa) })
}

// emitAnyAssertBlock is the guarded read of a comma-ok assertion on an
// `any`.
func (e *emitter) emitAnyAssertBlock(pa pendingTypeAssert) {
	x := e.emitExpr(pa.X)
	ok := adaIdent(pa.OKName)
	val := pa.any.getter + " (" + x + ")"
	if pa.any.unbounded {
		val = "Ada.Strings.Unbounded.To_Unbounded_String (" + val + ")"
	}
	e.println(ok + " := " + anyPkg + ".Has_Type (" + x + ", " + pa.any.kind + ");")
	if pa.LHSName == "" {
		return
	}
	e.println("if " + ok + " then")
	e.indent++
	e.println(adaIdent(pa.LHSName) + " := " + val + ";")
	e.indent--
	e.println("end if;")
}

// emitAnyTypeSwitch lowers a type switch over an `any` operand to an
// if/elsif chain of Has_Type tests; a typed arm binds the variable to
// the asserted value, the default arm to the `any` itself.
func (e *emitter) emitAnyTypeSwitch(s *ir.TypeSwitch) {
	e.openSwitch()
	defer e.closeLoop()
	if _, ok := s.X.(*ir.Ident); !ok {
		e.fail(fmt.Errorf("emit: type switch operand must be a plain identifier (got %T); it is rendered once per arm", s.X))
		return
	}
	v := s.Var
	if v == "_" {
		v = ""
	}
	targets := make([]anyTarget, len(s.Cases))
	typed := 0
	for i, c := range s.Cases {
		if c.Type == nil {
			continue
		}
		tg, err := e.anyTargetFor(c.Type)
		if err != nil {
			e.fail(err)
			return
		}
		targets[i] = tg
		typed++
	}
	x := e.emitExpr(s.X)
	arm := func(c *ir.TypeSwitchCase, tg *anyTarget) {
		if v == "" {
			e.emitStmtListOrNull(c.Body)
			return
		}
		armType := c.Type
		decl := adaIdent(v) + " : "
		if tg == nil {
			armType = &ir.AnyType{}
			decl += anyPkg + ".Any_Value := " + x
		} else {
			decl += tg.ada + " := " + tg.getter + " (" + x + ")"
		}
		prev, had := e.localTypes[v]
		prevU := e.unboundedStrings[v]
		e.localTypes[v] = armType
		delete(e.unboundedStrings, v) // a String constant, not Unbounded
		e.println("declare")
		e.indent++
		e.println(decl + ";")
		e.indent--
		e.println("begin")
		e.indent++
		e.emitStmtListOrNull(c.Body)
		e.indent--
		e.println("end;")
		if had {
			e.localTypes[v] = prev
		} else {
			delete(e.localTypes, v)
		}
		if prevU {
			e.unboundedStrings[v] = true
		}
	}
	if typed == 0 {
		for _, c := range s.Cases {
			arm(c, nil)
		}
		if len(s.Cases) == 0 {
			e.println("null;")
		}
		return
	}
	kw := "if"
	for i, c := range s.Cases {
		if c.Type == nil {
			continue
		}
		e.println(kw + " " + anyPkg + ".Has_Type (" + x + ", " + targets[i].kind + ") then")
		kw = "elsif"
		e.indent++
		arm(c, &targets[i])
		e.indent--
	}
	for _, c := range s.Cases {
		if c.Type == nil {
			e.println("else")
			e.indent++
			arm(c, nil)
			e.indent--
		}
	}
	e.println("end if;")
}
