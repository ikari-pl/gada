package emit

// Named results hidden by an inner declaration.
//
// A `return` stores its operands in the function's named results (an
// Ada function local or `out` parameter named after the Go result)
// before it leaves. When an inner block declares a variable with a
// result's name, the Go code
//
//	func run(v int) (code int) {
//	    defer cleanup()
//	    if code := check(v); code != 0 {
//	        return code          // stores the inner code in the result
//	    }
//	    ...
//
// would lower to `Code := Code;` inside the declare block of the inner
// `code`, which assigns the inner object to itself and leaves the
// result untouched. Such a result gets a second, reserved name in the
// subprogram's declarative region, an Ada 2022 subtype-less renaming
// of the same object that no Go declaration can hide:
//
//	Gada_Named_1 renames Code;
//	...
//	Gada_Named_1 := Code;    -- the inner Code
//
// and every `return` writes (or, for a bare `return`, reads) the
// result through it. A result no inner block redeclares keeps its
// plain name, so the common case emits nothing extra.

import (
	"strings"

	"github.com/gada-lang/gada/compiler/internal/ir"
)

// redeclaredResults is the set of fn's named results (by Go name) that
// a declaration nested anywhere in fn's body hides. Function literals
// are separate subprograms with their own results and are not walked.
func redeclaredResults(fn *ir.Function) map[string]bool {
	results := namedResultSet(fn)
	if len(results) == 0 {
		return nil
	}
	hit := map[string]bool{}
	note := func(name string) {
		if results[strings.ToLower(name)] {
			hit[strings.ToLower(name)] = true
		}
	}
	var stmt func(ir.Stmt)
	var walk func([]ir.Stmt)
	stmt = func(s ir.Stmt) {
		switch s := s.(type) {
		case *ir.Assign:
			if s.Define {
				for _, n := range definedNames(s) {
					note(n)
				}
			}
		case *ir.If:
			if s.Init != nil {
				stmt(s.Init)
			}
			walk(s.Then)
			walk(s.Else)
		case *ir.For:
			if s.Init != nil {
				stmt(s.Init)
			}
			walk(s.Body)
		case *ir.RangeStmt:
			if s.Define {
				note(s.KeyName)
				note(s.ValueName)
			}
			walk(s.Body)
		case *ir.TypeSwitch:
			note(s.Var)
			for _, c := range s.Cases {
				walk(c.Body)
			}
		case *ir.SelectStmt:
			for _, c := range s.Cases {
				note(c.ValueLHS)
				note(c.OKLHS)
				walk(c.Body)
			}
		}
	}
	walk = func(ss []ir.Stmt) {
		for _, s := range ss {
			stmt(s)
		}
	}
	walk(fn.Body)
	out := map[string]bool{}
	for _, r := range fn.Results {
		if r.Name != "" && r.Name != "_" && hit[strings.ToLower(r.Name)] {
			out[r.Name] = true
		}
	}
	return out
}

// recordResultAliases gives each named result of fn that an inner
// declaration hides its reserved alias (see the file comment), typed
// like the result.
func (e *emitter) recordResultAliases(fn *ir.Function) {
	e.resultAlias = nil
	hidden := redeclaredResults(fn)
	if len(hidden) == 0 {
		return
	}
	e.resultAlias = map[string]string{}
	for i, r := range fn.Results {
		if !hidden[r.Name] {
			continue
		}
		alias := hiddenGo("Named", i+1)
		e.resultAlias[r.Name] = alias
		e.localTypes[alias] = r.Type
		if e.unboundedStrings[r.Name] {
			e.unboundedStrings[alias] = true
		}
	}
}

// emitResultAliasDecls declares the aliases recordResultAliases chose
// (declarative region, after the results themselves).
func (e *emitter) emitResultAliasDecls(fn *ir.Function) {
	for _, r := range fn.Results {
		if alias, ok := e.resultAlias[r.Name]; ok {
			e.println(adaIdent(alias) + " renames " + adaIdent(r.Name) + ";")
		}
	}
}

// resultRef is the Go-side name a `return` in the current subprogram
// uses for fn's i-th result: its alias when an inner declaration hides
// it, its own name otherwise.
func (e *emitter) resultRef(fn *ir.Function, i int) string {
	name := resultGoName(fn, i)
	if fn == e.curFn {
		if alias, ok := e.resultAlias[name]; ok {
			return alias
		}
	}
	return name
}
