package emit

import (
	"fmt"

	"github.com/gada-lang/gada/compiler/internal/ir"
)

// Range loops and the loop exits that target them
// (roadmap/09-language-completeness.md, "range over slices, arrays,
// strings, integers, channels").
//
// Every range shape lowers to the same skeleton: a `declare` that
// evaluates the range expression once (Go evaluates it exactly once,
// before the first iteration), an Ada loop that walks a hidden cursor,
// and, per iteration, an inner `declare` that binds the Go iteration
// variables from the cursor:
//
//	declare
//	   <hidden state, the range expression evaluated once>
//	begin
//	   [Loop_N :] <loop header over the hidden cursor>
//	      declare
//	         K : <key type>   := <key at the cursor>;
//	         V : <value type> := <value at the cursor>;
//	      begin
//	         <body>
//	      end;
//	      [<<Continue_N>>]
//	      <advance the cursor, when the header does not>
//	   end loop [Loop_N];
//	end;
//
// The inner declare gives each iteration fresh variables — Go 1.22's
// per-iteration loop variables — and, because the cursor is hidden, a
// body that assigns to k or v cannot disturb the iteration (also Go's
// rule). The `=` form (`for k, v = range x`) assigns the existing
// variables instead of declaring new ones, so their last values stay
// visible after the loop.
//
// `break` exits the named Ada loop; `continue` jumps to the
// Continue_N label, which sits before the cursor advance. The loop
// name and label are emitted only when the body uses them.

// loopFrame is one enclosing Go loop on the emitter's loop stack; a nil
// entry is a `select` or type switch, which a bare `break` targets in
// Go.
type loopFrame struct {
	name string // Ada loop name ("Loop_N"), set when the body breaks
	cont string // continue label ("Continue_N"), set when the body continues
}

// openLoop pushes the frame for a loop whose Go body is body and
// returns it. Pair with closeLoop.
func (e *emitter) openLoop(body []ir.Stmt) *loopFrame {
	e.loopCounter++
	brk, cont := branchUses(body)
	f := &loopFrame{}
	if brk {
		f.name = fmt.Sprintf("Gada_Loop_%d", e.loopCounter)
	}
	if cont {
		f.cont = fmt.Sprintf("Gada_Continue_%d", e.loopCounter)
	}
	e.loopStack = append(e.loopStack, f)
	return f
}

func (e *emitter) closeLoop() { e.loopStack = e.loopStack[:len(e.loopStack)-1] }

// openSwitch pushes the frame of a `select` or type switch: a bare
// `break` inside it leaves the switch, not the loop around it.
func (e *emitter) openSwitch() { e.loopStack = append(e.loopStack, nil) }

// head is the loop-name prefix of the Ada loop statement.
func (f *loopFrame) head() string {
	if f.name == "" {
		return ""
	}
	return f.name + " : "
}

// end closes the Ada loop statement.
func (f *loopFrame) end() string {
	if f.name == "" {
		return "end loop;"
	}
	return "end loop " + f.name + ";"
}

// emitContinueLabel places the continue target: after the body, before
// any cursor advance.
func (e *emitter) emitContinueLabel(f *loopFrame) {
	if f.cont != "" {
		e.println("<<" + f.cont + ">>")
	}
}

// branchUses reports whether body holds a `break` / `continue` aimed at
// the loop whose body it is: nested loops own their own, and a `break`
// inside a select or type switch leaves that statement instead.
func branchUses(body []ir.Stmt) (brk, cont bool) {
	var walk func(ss []ir.Stmt, inSwitch bool)
	walk = func(ss []ir.Stmt, inSwitch bool) {
		for _, s := range ss {
			switch s := s.(type) {
			case *ir.Branch:
				if s.Tok == "continue" {
					cont = true
				} else if !inSwitch {
					brk = true
				}
			case *ir.If:
				walk(s.Then, inSwitch)
				walk(s.Else, inSwitch)
			case *ir.TypeSwitch:
				for _, c := range s.Cases {
					walk(c.Body, true)
				}
			case *ir.SelectStmt:
				for _, c := range s.Cases {
					walk(c.Body, true)
				}
			}
		}
	}
	walk(body, false)
	return brk, cont
}

// emitBranch lowers a bare `break` / `continue` against the innermost
// enclosing loop.
func (e *emitter) emitBranch(b *ir.Branch) {
	if b.Label != "" {
		e.fail(fmt.Errorf("emit: labelled %s is not supported yet (roadmap/09-language-completeness.md, control-flow item)", b.Tok))
		return
	}
	for i := len(e.loopStack) - 1; i >= 0; i-- {
		f := e.loopStack[i]
		if f == nil {
			if b.Tok == "break" {
				e.fail(fmt.Errorf("emit: break out of a select or type switch is not supported yet (roadmap/09-language-completeness.md, control-flow item)"))
				return
			}
			continue
		}
		switch {
		case b.Tok == "break" && f.name != "":
			e.println("exit " + f.name + ";")
		case b.Tok == "continue" && f.cont != "":
			e.println("goto " + f.cont + ";")
		default:
			e.fail(fmt.Errorf("emit: internal — %s not pre-scanned for its loop", b.Tok))
		}
		return
	}
	e.fail(fmt.Errorf("emit: %s outside a loop", b.Tok))
}

const unboundedString = "Ada.Strings.Unbounded.Unbounded_String"

// iterVar is one Go iteration variable of a range loop.
type iterVar struct {
	name    string  // Go name; "" when absent or blank
	typ     ir.Type // Go type, bound in localTypes for the body
	adaType string  // Ada subtype of the declared variable
	init    string  // Ada value at the cursor (Unbounded_String for strings)
}

// emitIteration emits one iteration's binding of vars followed by the
// loop body (see the file comment for the shape).
func (e *emitter) emitIteration(s *ir.RangeStmt, vars []iterVar) {
	if !s.Define {
		for _, v := range vars {
			if v.name == "" {
				continue
			}
			init := v.init
			if v.adaType == unboundedString && !e.unboundedStrings[v.name] {
				init = "Ada.Strings.Unbounded.To_String (" + init + ")"
			}
			e.println(adaIdent(v.name) + " := " + init + ";")
		}
		e.emitStmtListOrNull(s.Body)
		return
	}
	restore := e.bindIterVars(vars)
	defer restore()
	var decls []string
	for _, v := range vars {
		if v.name != "" {
			// Not `constant`: Go lets the body assign the variable.
			decls = append(decls, adaIdent(v.name)+" : "+v.adaType+" := "+v.init+";")
		}
	}
	if len(decls) == 0 {
		e.emitStmtListOrNull(s.Body)
		return
	}
	e.println("declare")
	e.indent++
	for _, d := range decls {
		e.println(d)
	}
	e.indent--
	e.println("begin")
	e.indent++
	e.emitStmtListOrNull(s.Body)
	e.indent--
	e.println("end;")
}

// bindIterVars types the iteration variables for the body (string
// ones are Unbounded_String locals like every Go string local) and
// returns the function that restores the enclosing bindings, so a
// same-named variable after the loop keeps its own type.
func (e *emitter) bindIterVars(vars []iterVar) func() {
	type prev struct {
		t       ir.Type
		had     bool
		unbound bool
	}
	saved := map[string]prev{}
	for _, v := range vars {
		if v.name == "" {
			continue
		}
		if _, done := saved[v.name]; !done {
			t, had := e.localTypes[v.name]
			saved[v.name] = prev{t, had, e.unboundedStrings[v.name]}
		}
		e.localTypes[v.name] = v.typ
		e.unboundedStrings[v.name] = v.adaType == unboundedString
	}
	return func() {
		for name, p := range saved {
			if p.had {
				e.localTypes[name] = p.t
			} else {
				delete(e.localTypes, name)
			}
			e.unboundedStrings[name] = p.unbound
		}
	}
}

// rangeXType is the type of the range expression: the translator's
// *types.Info type, else the tracked type of an identifier.
func (e *emitter) rangeXType(s *ir.RangeStmt) ir.Type {
	if s.XType != nil {
		return s.XType
	}
	if id, ok := s.X.(*ir.Ident); ok {
		return e.localTypes[id.Name]
	}
	return nil
}

// noteRangeNeeds sets the with-clause flags a range statement's
// lowering needs; it runs in the pre-pass, before the withs print.
func (e *emitter) noteRangeNeeds(s *ir.RangeStmt) {
	switch t := e.rangeXType(s).(type) {
	case *ir.StringType:
		e.needsCoreUTF8 = true
	case *ir.SliceType:
		if _, isStr := t.Elem.(*ir.StringType); isStr {
			e.needsUnbounded = true
		}
	}
}

// emitRangeStmt dispatches on the range expression's type.
func (e *emitter) emitRangeStmt(s *ir.RangeStmt) {
	switch t := e.rangeXType(s).(type) {
	case *ir.MapType:
		e.emitRangeMap(s, t)
	case *ir.SliceType:
		e.emitRangeSlice(s, t)
	case *ir.StringType:
		e.emitRangeString(s)
	case *ir.IntType:
		e.emitRangeInt(s)
	case *ir.ChanType:
		e.emitRangeChan(s, t)
	case nil:
		e.fail(fmt.Errorf("emit: range expression has no known type (%T)", s.X))
	default:
		e.fail(fmt.Errorf("emit: range over %T is not supported (maps, slices, strings, int and channels are)", t))
	}
}

// emitRangeMap walks a map with the runtime cursor protocol:
//
//	declare
//	   Cursor_N : P.Cursor := P.First (M);
//	begin
//	   while P.Has_Element (M, Cursor_N) loop
//	      <iteration: k := P.Key (M, Cursor_N), v := P.Value (M, Cursor_N)>
//	      Cursor_N := P.Next (M, Cursor_N);
//	   end loop;
//	end;
//
// M is re-read each step, so it must be a plain identifier.
func (e *emitter) emitRangeMap(s *ir.RangeStmt, mt *ir.MapType) {
	if _, ok := s.X.(*ir.Ident); !ok {
		e.fail(fmt.Errorf("emit: range over a map needs a map variable (got %T)", s.X))
		return
	}
	pkg, err := mapPkgFor(mt)
	if err != nil {
		e.fail(err)
		return
	}
	kBase, _ := mapKeyBaseName(mt.Key)
	vBase, _ := mapValueBaseName(mt.Value)
	kAda, vAda := adaOfBase(kBase), adaOfBase(vBase)
	m := e.emitExpr(s.X)
	e.rangeCounter++
	cur := fmt.Sprintf("Gada_Cursor_%d", e.rangeCounter)
	f := e.openLoop(s.Body)
	defer e.closeLoop()
	e.println("declare")
	e.indent++
	e.println(cur + " : " + pkg + ".Cursor := " + pkg + ".First (" + m + ");")
	e.indent--
	e.println("begin")
	e.indent++
	e.println(f.head() + "while " + pkg + ".Has_Element (" + m + ", " + cur + ") loop")
	e.indent++
	e.emitIteration(s, []iterVar{
		{s.KeyName, mt.Key, kAda, pkg + ".Key (" + m + ", " + cur + ")"},
		{s.ValueName, mt.Value, vAda, pkg + ".Value (" + m + ", " + cur + ")"},
	})
	e.emitContinueLabel(f)
	e.println(cur + " := " + pkg + ".Next (" + m + ", " + cur + ");")
	e.indent--
	e.println(f.end())
	e.indent--
	e.println("end;")
}

// emitRangeSlice walks a slice by index over a copy of the slice
// value taken once (Go's range evaluates x once; a Gada.Core.Slices
// value shares its backing array, so element writes made during the
// loop are still seen, and an append to the variable is not):
//
//	declare
//	   Range_N : constant <slice type> := <x>;
//	begin
//	   for Index_N in 0 .. <len> - 1 loop
//	      <iteration: k := Index_N, v := element Index_N>
//	   end loop;
//	end;
//
// []string and []byte are Ada.Containers vectors, which copy by
// value: the snapshot does not see element writes made during the
// loop (docs/imperfections.md).
func (e *emitter) emitRangeSlice(s *ir.RangeStmt, st *ir.SliceType) {
	tname, err := e.typeName(st)
	if err != nil {
		e.fail(err)
		return
	}
	pkg, err := slicePkgFor(st.Elem)
	if err != nil {
		e.fail(err)
		return
	}
	x := e.emitExpr(s.X)
	e.rangeCounter++
	n := e.rangeCounter
	rv := fmt.Sprintf("Gada_Range_%d", n)
	idx := fmt.Sprintf("Gada_Index_%d", n)
	length := pkg + ".Len (" + rv + ")"
	elem := pkg + ".Element (" + rv + ", " + idx + " + 1)"
	key := adaInt + " (" + idx + ")"
	var vAda string
	switch st.Elem.(type) {
	case *ir.StringType:
		length = "Integer (" + pkg + ".Length (" + rv + "))"
		vAda = unboundedString
	case *ir.ByteType:
		length = "Integer (" + pkg + ".Length (" + rv + "))"
		vAda = "Character"
	default:
		vAda, err = e.typeName(st.Elem)
		if err != nil {
			e.fail(err)
			return
		}
	}
	f := e.openLoop(s.Body)
	defer e.closeLoop()
	e.println("declare")
	e.indent++
	e.println(rv + " : constant " + tname + " := " + x + ";")
	e.indent--
	e.println("begin")
	e.indent++
	e.println(f.head() + "for " + idx + " in 0 .. " + length + " - 1 loop")
	e.indent++
	e.emitIteration(s, []iterVar{
		{s.KeyName, &ir.IntType{}, adaInt, key},
		{s.ValueName, st.Elem, vAda, elem},
	})
	e.emitContinueLabel(f)
	e.indent--
	e.println(f.end())
	e.indent--
	e.println("end;")
}

// emitRangeString walks a string by UTF-8 rune: k is the byte offset
// of each rune, v the rune (a Gada.Core.Ints.Int32 — the
// numeric-types item), and a malformed byte yields U+FFFD with width 1
// (Gada.Core.UTF8.Decode_Rune):
//
//	declare
//	   Str_N    : constant String := <x>;
//	   Offset_N : Natural := 0;
//	   Rune_N   : Integer;
//	   Width_N  : Positive;
//	begin
//	   while Offset_N < Str_N'Length loop
//	      Gada.Core.UTF8.Decode_Rune
//	        (Str_N, Str_N'First + Offset_N, Rune_N, Width_N);
//	      <iteration: k := Offset_N, v := Rune_N>
//	      Offset_N := Offset_N + Width_N;
//	   end loop;
//	end;
func (e *emitter) emitRangeString(s *ir.RangeStmt) {
	runeAda := intsUnit + ".Int32" // Go rune
	x := e.emitExpr(s.X)
	e.rangeCounter++
	n := e.rangeCounter
	str := fmt.Sprintf("Gada_Str_%d", n)
	off := fmt.Sprintf("Gada_Offset_%d", n)
	r := fmt.Sprintf("Gada_Rune_%d", n)
	w := fmt.Sprintf("Gada_Width_%d", n)
	f := e.openLoop(s.Body)
	defer e.closeLoop()
	e.println("declare")
	e.indent++
	e.println(str + " : constant String := " + x + ";")
	e.println(off + " : Natural := 0;")
	e.println(r + " : Integer;")
	e.println(w + " : Positive;")
	e.indent--
	e.println("begin")
	e.indent++
	e.println(f.head() + "while " + off + " < " + str + "'Length loop")
	e.indent++
	e.println("Gada.Core.UTF8.Decode_Rune (" + str + ", " + str + "'First + " + off + ", " + r + ", " + w + ");")
	e.emitIteration(s, []iterVar{
		{s.KeyName, &ir.IntType{}, adaInt, adaInt + " (" + off + ")"},
		{s.ValueName, &ir.IntType{Kind: "int32"}, runeAda, runeAda + " (" + r + ")"},
	})
	e.emitContinueLabel(f)
	e.println(off + " := " + off + " + " + w + ";")
	e.indent--
	e.println(f.end())
	e.indent--
	e.println("end;")
}

// emitRangeInt is Go 1.22's `for i := range n`: n is evaluated once
// and i runs 0 .. n-1 (no iterations when n <= 0).
//
//	declare
//	   Count_N : constant <x's integer type> := <x>;
//	begin
//	   for Index_N in 1 .. Count_N loop
//	      <iteration: i := Index_N - 1>
//	   end loop;
//	end;
func (e *emitter) emitRangeInt(s *ir.RangeStmt) {
	if s.ValueName != "" {
		e.fail(fmt.Errorf("emit: range over an integer permits only one iteration variable"))
		return
	}
	x := e.emitExpr(s.X)
	e.rangeCounter++
	n := e.rangeCounter
	cnt := fmt.Sprintf("Gada_Count_%d", n)
	idx := fmt.Sprintf("Gada_Index_%d", n)
	f := e.openLoop(s.Body)
	defer e.closeLoop()
	e.println("declare")
	e.indent++
	cntType, err := e.typeName(s.XType)
	if err != nil {
		e.fail(err)
		return
	}
	e.println(cnt + " : constant " + cntType + " := " + x + ";")
	e.indent--
	e.println("begin")
	e.indent++
	// 1 .. Count, not 0 .. Count - 1: with Go's wrapping operators
	// `Count - 1` would wrap for an unsigned count of 0 (and for
	// MinInt), turning an empty loop into a huge one.
	e.println(f.head() + "for " + idx + " in 1 .. " + cnt + " loop")
	e.indent++
	e.emitIteration(s, []iterVar{{s.KeyName, s.XType, cntType, idx + " - 1"}})
	e.emitContinueLabel(f)
	e.indent--
	e.println(f.end())
	e.indent--
	e.println("end;")
}

// emitRangeChan receives until the channel is closed and drained; the
// single iteration variable (Go's key position) is the element.
//
//	declare
//	   Chan_N  : constant P.Channel := <x>;
//	   Value_N : <elem>;
//	   OK_N    : Boolean;
//	begin
//	   loop
//	      P.Receive (Chan_N, Value_N, OK_N);
//	      exit when not OK_N;
//	      <iteration: v := Value_N>
//	   end loop;
//	end;
func (e *emitter) emitRangeChan(s *ir.RangeStmt, ct *ir.ChanType) {
	if s.ValueName != "" {
		e.fail(fmt.Errorf("emit: range over a channel permits only one iteration variable"))
		return
	}
	pkg, err := e.chanPkgForT(ct.Elem)
	if err != nil {
		e.fail(err)
		return
	}
	elem := "Boolean" // chan time.Time rides a Boolean-element channel
	if pkg != "Gada.Std.Time.Time_Channels" {
		if elem, err = e.typeName(ct.Elem); err != nil {
			e.fail(err)
			return
		}
	} else if s.KeyName != "" {
		e.fail(fmt.Errorf("emit: binding the value of a range over chan time.Time is not supported (its runtime channel carries no Time)"))
		return
	}
	x := e.emitExpr(s.X)
	e.rangeCounter++
	n := e.rangeCounter
	ch := fmt.Sprintf("Gada_Chan_%d", n)
	val := fmt.Sprintf("Gada_Value_%d", n)
	ok := fmt.Sprintf("Gada_OK_%d", n)
	f := e.openLoop(s.Body)
	defer e.closeLoop()
	e.println("declare")
	e.indent++
	e.println(ch + " : constant " + pkg + ".Channel := " + x + ";")
	e.println(val + " : " + elem + ";")
	e.println(ok + " : Boolean;")
	e.indent--
	e.println("begin")
	e.indent++
	e.println(f.head() + "loop")
	e.indent++
	e.println(pkg + ".Receive (" + ch + ", " + val + ", " + ok + ");")
	e.println("exit when not " + ok + ";")
	e.emitIteration(s, []iterVar{{s.KeyName, ct.Elem, elem, val}})
	e.emitContinueLabel(f)
	e.indent--
	e.println(f.end())
	e.indent--
	e.println("end;")
}
