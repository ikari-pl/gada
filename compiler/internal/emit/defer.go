package emit

// Defer sites (Go `defer f(args)`).
//
// Each defer site of a function is hoisted to the function's
// declarative region as a parameterless closure plus a
// Gada.Core.Defer.Defer_Block whose finalisation calls it at scope exit
// (also under exception unwind): reverse declaration order is Go's LIFO
// order. Two Go rules need state the static block does not have:
//
//   - a deferred call runs only if its defer statement *executed*
//     (`if flag { defer … }`): each site has an armed flag, set by the
//     defer statement, and the closure calls only when it is set;
//   - the function value and arguments are evaluated *at the defer
//     statement*, not at exit: each non-constant argument is evaluated
//     into a capture object of the region when the defer statement runs,
//     and the closure passes the captures. This also keeps the closure
//     independent of locals declared in nested blocks (a mid-body `:=`,
//     a range variable), which it could not see.
//
//	procedure Gada_Defer_Closure_1 is
//	begin
//	   if Gada_Defer_Armed_1 then
//	      F (Gada_Defer_Arg_2);
//	   end if;
//	end Gada_Defer_Closure_1;
//	…
//	Gada_Defer_Arg_2 := X;          -- at the defer statement
//	Gada_Defer_Armed_1 := True;
//
// Without loops, the defer statements that execute do so in source
// order, so reverse declaration order is reverse execution order. A
// defer inside a loop runs once per iteration and needs a dynamic list
// of deferred calls (the closures item); it is rejected.

import (
	"fmt"

	"github.com/gada-lang/gada/compiler/internal/ir"
)

// deferSite is the emitted state of one defer statement.
type deferSite struct {
	armed    string         // Ada name of the armed flag
	captures []deferCapture // argument captures, in argument order
	call     ir.Stmt        // the call, with captured args replaced
}

// deferCapture evaluates expr into the capture object goName.
type deferCapture struct {
	goName string
	expr   ir.Expr
}

// loopDefers returns the defer statements of body that sit inside a
// loop (in the same function).
func loopDefers(body []ir.Stmt) map[*ir.DeferStmt]bool {
	out := map[*ir.DeferStmt]bool{}
	var walk func([]ir.Stmt, bool)
	walk = func(ss []ir.Stmt, inLoop bool) {
		for _, s := range ss {
			switch s := s.(type) {
			case *ir.DeferStmt:
				if inLoop {
					out[s] = true
				}
			case *ir.If:
				walk(s.Then, inLoop)
				walk(s.Else, inLoop)
			case *ir.For:
				walk(s.Body, true)
			case *ir.RangeStmt:
				walk(s.Body, true)
			case *ir.TypeSwitch:
				for _, c := range s.Cases {
					walk(c.Body, inLoop)
				}
			case *ir.SelectStmt:
				for _, c := range s.Cases {
					walk(c.Body, inLoop)
				}
			}
		}
	}
	walk(body, false)
	return out
}

// isConstArg reports whether an argument needs no capture: a literal
// has the same value at the defer statement and at exit.
func isConstArg(x ir.Expr) bool {
	_, ok := x.(*ir.Lit)
	return ok
}

// emitDeferSite declares (declarative region) the armed flag and the
// argument captures of the n-th defer site, then its closure.
func (e *emitter) emitDeferSite(n int, d *ir.DeferStmt) {
	if !e.checkDeferLocals(d) {
		return
	}
	site := &deferSite{armed: fmt.Sprintf("Gada_Defer_Armed_%d", n)}
	e.println(site.armed + " : Boolean := False;")
	// A deferred function literal is declared with its site, ahead of
	// the closure that calls it (closure.go).
	if c, ok := d.Call.(*ir.Call); ok {
		if fl, ok := c.Fun.(*ir.FuncLit); ok {
			e.emitLitSubprogram(fl)
		}
	}
	var args []ir.Expr
	switch c := d.Call.(type) {
	case *ir.Call:
		args = c.Args
	case *ir.BuiltinCall:
		args = c.Args
	default:
		e.fail(fmt.Errorf("emit: defer holds unexpected stmt %T", d.Call))
		return
	}
	captured := make([]ir.Expr, len(args))
	for k, a := range args {
		if isConstArg(a) {
			captured[k] = a
			continue
		}
		var t ir.Type
		if k < len(d.ArgTypes) {
			t = d.ArgTypes[k]
		}
		if t == nil {
			e.fail(fmt.Errorf("emit: defer: the type of argument %d is unknown, so it cannot be evaluated at the defer statement", k+1))
			return
		}
		tp, ok := e.declareTemp("Defer_Arg", t, "")
		if !ok {
			return
		}
		site.captures = append(site.captures, deferCapture{goName: tp.goName, expr: a})
		captured[k] = &ir.Ident{Name: tp.goName}
	}
	switch c := d.Call.(type) {
	case *ir.Call:
		cc := *c
		cc.Args = captured
		site.call = &cc
	case *ir.BuiltinCall:
		cb := *c
		cb.Args = captured
		site.call = &cb
	}
	if e.deferSites == nil {
		e.deferSites = map[*ir.DeferStmt]*deferSite{}
	}
	e.deferSites[d] = site

	e.println(fmt.Sprintf("procedure Gada_Defer_Closure_%d is", n))
	e.println("begin")
	e.indent++
	e.println("if " + site.armed + " then")
	e.indent++
	// Go's recover rule (anyval.go): arm the recover token for a
	// deferred function that calls recover() itself.
	arm := e.curPanicFrame && e.calleeRecovers(site.call)
	if arm {
		e.println(panicPkg + ".Arm_Recover (" + panicBase + ");")
	}
	switch c := site.call.(type) {
	case *ir.Call:
		e.emitCallStmt(c)
	case *ir.BuiltinCall:
		if c.Name == "recover" {
			// `defer recover()`: recover is not called *by* a deferred
			// function, so it stops nothing (Go spec).
			e.println("null;")
			break
		}
		e.emitBuiltinStmt(c)
	}
	if arm {
		e.println(panicPkg + ".Disarm_Recover;")
	}
	e.indent--
	e.println("end if;")
	e.indent--
	if e.curPanicFrame {
		// A panic escaping the deferred call keeps unwinding the frame
		// (it leaves Finalize as Program_Error; Settle reads the record).
		e.println("exception")
		e.indent++
		e.println("when E : others =>")
		e.indent++
		e.println(panicPkg + ".Deferred_Raise (E, " + panicBase + ", " + deferPanicked + ");")
		if arm {
			// Close the armed level Arm_Recover opened.
			e.println(panicPkg + ".Disarm_Recover;")
		}
		e.println("raise;")
		e.indent -= 2
	}
	e.println(fmt.Sprintf("end Gada_Defer_Closure_%d;", n))
}

// emitDeferArm lowers the defer statement itself: evaluate the
// arguments into their captures, then arm the site.
func (e *emitter) emitDeferArm(d *ir.DeferStmt) {
	site, ok := e.deferSites[d]
	if !ok {
		e.fail(fmt.Errorf("emit: defer statement was not hoisted (internal error)"))
		return
	}
	for _, c := range site.captures {
		// Through emitStmt, so a literal the argument calls is declared.
		e.emitStmt(&ir.Assign{LHS: []ir.Expr{&ir.Ident{Name: c.goName}}, RHS: []ir.Expr{c.expr}})
	}
	e.println(site.armed + " := True;")
}
