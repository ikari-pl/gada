package emit

import (
	"github.com/gada-lang/gada/compiler/internal/ir"
)

// Three-clause for loops (roadmap/09-language-completeness.md,
// "Statements").
//
// Go evaluates a for loop's condition before every iteration, and the
// body may change anything the condition reads, the loop variable
// included. An Ada `for I in Lo .. Hi loop` evaluates its bounds once
// and makes I a constant, so the counting-loop fast path
// (`for i := lo; i < hi; i++` -> `for I in T range Lo .. Hi - 1`) is
// taken only when that is unobservable: the body never writes the loop
// variable, and the bound is a pure expression over literals and
// locals the body never writes nor lets anything else write (no `&x`,
// no method call through x). Every other three-clause loop lowers to
// the general shape, which re-evaluates the condition each iteration:
//
//	declare
//	   I : T := <init>;          -- a define in the init clause
//	begin
//	   [Loop_N :] loop
//	      exit when not (<cond>);   -- as `if not cond then exit`
//	      <body>
//	      [<<Continue_N>>]
//	      <post>
//	   end loop [Loop_N];
//	end;

// emitGeneralFor lowers a three-clause for loop the counting-loop fast
// path does not cover (see the file comment).
func (e *emitter) emitGeneralFor(f *ir.For) {
	if f.Init != nil {
		rest := &ir.For{Cond: f.Cond, Post: f.Post, Body: f.Body}
		if a, ok := f.Init.(*ir.Assign); ok && a.Define {
			// The define scopes over the loop alone, exactly a declare
			// block wrapping the init and the loop (as for `if init;`).
			if fwds := e.unhoisted(stmtForwards(a)); len(fwds) > 0 {
				e.emitWithForwards(fwds, func() { e.emitScopedDefines([]ir.Stmt{a, rest}) })
				return
			}
			e.emitScopedDefines([]ir.Stmt{a, rest})
			return
		}
		e.emitStmt(f.Init)
		e.emitGeneralFor(rest)
		return
	}
	body := f.Body
	if f.Cond != nil {
		// The condition check is the first statement of each
		// iteration: a `break` when it is false, so a condition that
		// needs statements of its own (a forwarded multi-value call)
		// goes through the ordinary if lowering.
		check := &ir.If{
			Cond: &ir.UnaryOp{Op: "!", X: f.Cond},
			Then: []ir.Stmt{&ir.Branch{Tok: "break"}},
		}
		body = append([]ir.Stmt{check}, f.Body...)
	}
	lf := e.openLoop(body)
	defer e.closeLoop()
	e.println(lf.head() + "loop")
	e.indent++
	e.emitStmtListOrNull(body)
	e.emitContinueLabel(lf)
	if f.Post != nil {
		e.emitStmt(f.Post)
	}
	e.indent--
	e.println(lf.end())
}

// countingLoopStable reports whether the counting loop over v ending
// before end can use an Ada for loop: body never writes v, and end
// reads only literals and locals body never writes (see the file
// comment).
func (e *emitter) countingLoopStable(v string, end ir.Expr, body []ir.Stmt) bool {
	written := writtenNames(body)
	if written[v] {
		return false
	}
	return e.stableBound(end, written)
}

// stableBound reports whether x is a pure expression whose value
// cannot change while a body that writes the names in written runs.
func (e *emitter) stableBound(x ir.Expr, written map[string]bool) bool {
	switch x := x.(type) {
	case *ir.Lit:
		return true
	case *ir.Ident:
		return e.stableLocal(x.Name, written)
	case *ir.UnaryOp:
		switch x.Op {
		case "-", "+", "^":
			return e.stableBound(x.X, written)
		}
	case *ir.BinOp:
		switch x.Op {
		case "+", "-", "*", "/", "%", "&", "|", "^", "&^", "<<", ">>":
			return e.stableBound(x.X, written) && e.stableBound(x.Y, written)
		}
	case *ir.Convert:
		return e.stableBound(x.X, written)
	case *ir.BuiltinCall:
		// len of a string or slice local: only reassigning the local
		// changes it (an element store does not).
		if x.Name != "len" || len(x.Args) != 1 {
			return false
		}
		id, ok := x.Args[0].(*ir.Ident)
		if !ok || !e.stableLocal(id.Name, written) {
			return false
		}
		switch e.localTypes[id.Name].(type) {
		case *ir.StringType, *ir.SliceType:
			return true
		}
	}
	return false
}

// stableLocal reports whether name is a subprogram-local variable the
// body never writes. A package var is never stable: any call may
// write it.
func (e *emitter) stableLocal(name string, written map[string]bool) bool {
	if written[name] {
		return false
	}
	if _, global := e.globalTypes[name]; global {
		return false
	}
	_, local := e.localTypes[name]
	return local
}

// writtenNames returns the variables body may write: every name
// assigned or (re)declared, the root of every assigned field, every
// name whose address is taken, every receiver of a method call
// (a pointer method writes through &x), and every name a range,
// select or type switch binds. Element stores (`s[i] = v`) do not
// write the slice variable itself.
func writtenNames(body []ir.Stmt) map[string]bool {
	out := map[string]bool{}
	var root func(x ir.Expr)
	root = func(x ir.Expr) {
		switch x := x.(type) {
		case *ir.Ident:
			out[x.Name] = true
		case *ir.Selector:
			root(x.X)
		case *ir.UnaryOp:
			if x.Op == "*" {
				root(x.X)
			}
		}
	}
	expr := func(x ir.Expr) {
		exprAny(x, func(y ir.Expr) bool {
			switch y := y.(type) {
			case *ir.UnaryOp:
				if y.Op == "&" {
					root(y.X)
				}
			case *ir.Call:
				if sel, ok := y.Fun.(*ir.Selector); ok {
					root(sel.X)
				}
			}
			return false
		})
	}
	var stmts func(ss []ir.Stmt)
	var stmt func(s ir.Stmt)
	stmt = func(s ir.Stmt) {
		switch s := s.(type) {
		case *ir.Assign:
			for _, l := range s.LHS {
				if _, elem := l.(*ir.IndexExpr); !elem {
					root(l)
				}
				expr(l)
			}
			for _, r := range s.RHS {
				expr(r)
			}
		case *ir.If:
			if s.Init != nil {
				stmt(s.Init)
			}
			expr(s.Cond)
			stmts(s.Then)
			stmts(s.Else)
		case *ir.For:
			if s.Init != nil {
				stmt(s.Init)
			}
			expr(s.Cond)
			if s.Post != nil {
				stmt(s.Post)
			}
			stmts(s.Body)
		case *ir.RangeStmt:
			out[s.KeyName] = true
			out[s.ValueName] = true
			expr(s.X)
			stmts(s.Body)
		case *ir.Call:
			expr(s)
		case *ir.BuiltinCall:
			expr(s)
		case *ir.ExprStmt:
			expr(s.X)
		case *ir.Return:
			for _, r := range s.Results {
				expr(r)
			}
		case *ir.DeferStmt:
			stmt(s.Call)
		case *ir.GoStmt:
			stmt(s.Call)
		case *ir.ChanSend:
			expr(s.Chan)
			expr(s.Value)
		case *ir.SelectStmt:
			for _, c := range s.Cases {
				out[c.ValueLHS] = true
				out[c.OKLHS] = true
				expr(c.Chan)
				expr(c.Value)
				stmts(c.Body)
			}
		case *ir.TypeSwitch:
			out[s.Var] = true
			expr(s.X)
			for _, c := range s.Cases {
				stmts(c.Body)
			}
		}
	}
	stmts = func(ss []ir.Stmt) {
		for _, s := range ss {
			stmt(s)
		}
	}
	stmts(body)
	delete(out, "")
	return out
}
