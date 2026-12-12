// Package translate converts a Go AST file into the GADA intermediate
// representation defined in compiler/internal/ir.
//
// Phase 1 scope: the small handful of constructs needed by the
// `hello, GADA` corpus and the nine other small fixtures listed in
// roadmap/01-minimal-transpiler.md. Anything outside that subset
// returns a typed "feature not supported in Phase 1" error so the
// caller can surface a clear message instead of producing
// silently-wrong IR. Each later phase widens the supported subset by
// adding cases to the dispatch switches below.
//
// The translator is intentionally syntax-driven: it works from the
// raw *ast.File and does not (yet) require *types.Info. The corpus
// uses only basic types resolvable by identifier name, and the
// emitter consumes the same names. Later phases will plumb info
// through to disambiguate, e.g., method calls vs. selector
// expressions on packages.
package translate

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"sort"
	"strconv"
	"strings"

	"github.com/gada-lang/gada/compiler/internal/ir"
)

// File translates a parsed Go AST file into a one-file *ir.Package.
//
// The returned package contains exactly one *ir.File whose Name is
// left empty; the driver in compiler/cmd/gada knows the source path
// and is expected to set it before further processing. Tests do the
// same so goldens are stable.
//
// info may be nil; Phase 1 does not consult it. The parameter is
// kept in the signature so later phases need not break callers.
func File(f *ast.File, info *types.Info) (*ir.Package, error) {
	if f == nil {
		return nil, fmt.Errorf("translate: nil ast.File")
	}
	tr, err := newTranslator(f, info)
	if err != nil {
		return nil, err
	}
	if f.Name == nil {
		return nil, fmt.Errorf("translate: file has no package clause")
	}

	pkg := &ir.Package{Name: f.Name.Name}
	irFile := &ir.File{}

	// f.Imports preserves source-declaration order; that order ends
	// up in the IR so the emitter can produce a stable Ada `with`
	// list.
	for _, imp := range f.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			return nil, fmt.Errorf("translate: bad import path %s: %w", imp.Path.Value, err)
		}
		irFile.Imports = append(irFile.Imports, path)
		if imp.Name != nil {
			// Renamed import: the emitter must resolve `alias.Member`
			// through the same local name the translator bound.
			if irFile.Aliases == nil {
				irFile.Aliases = map[string]string{}
			}
			irFile.Aliases[path] = imp.Name.Name
		}
	}

	initFuncs := 0
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.GenDecl:
			// Imports are already collected via f.Imports above. `type`
			// declarations become *ir.TypeDecl (Phase 4 — the reflect
			// layer registers metadata per defined type), `var` names
			// *ir.VarDecl; constants are inlined at each use.
			switch d.Tok {
			case token.IMPORT:
				// already handled via f.Imports above
			case token.CONST:
				// Every use is inlined as a literal (constLit), which
				// needs *types.Info; the declaration emits nothing.
				if info == nil {
					return nil, fmt.Errorf("translate: package-level const needs *types.Info (uses are inlined as literals)")
				}
			case token.VAR:
				vds, err := tr.transPkgVars(d)
				if err != nil {
					return nil, err
				}
				for _, vd := range vds {
					irFile.Decls = append(irFile.Decls, vd)
				}
			case token.TYPE:
				for _, spec := range d.Specs {
					td, err := tr.transTypeDecl(spec.(*ast.TypeSpec))
					if err != nil {
						return nil, err
					}
					if td == nil {
						continue // an alias: no type of its own
					}
					irFile.Decls = append(irFile.Decls, td)
				}
			}
		case *ast.FuncDecl:
			fn, err := tr.transFunc(d)
			if err != nil {
				return nil, err
			}
			if d.Recv == nil && d.Name.Name == "init" {
				// A package may declare any number of init funcs; none
				// can be named by user code, so each gets a hidden
				// name the emitter calls at program start.
				initFuncs++
				fn.Name = ir.InitFuncName(initFuncs)
			}
			irFile.Decls = append(irFile.Decls, fn)
		default:
			return nil, fmt.Errorf("translate: unsupported top-level decl %T", d)
		}
	}

	tr.sortVarsByInitOrder(irFile.Decls)
	pkg.Files = []*ir.File{irFile}
	return pkg, nil
}

// sortVarsByInitOrder reorders the initialised package-level VarDecls
// in decls (in place, within the slots they already occupy) into Go's
// initialisation order, types.Info.InitOrder, which resolves
// dependencies through the functions an initialiser calls (`var b =
// f(); var a = 1` with f reading a initialises a first). Vars without
// an initialiser stay put: their zero value depends on nothing. The
// emitter declares and initialises package vars in IR order, so this
// order is the program's.
func (tr *translator) sortVarsByInitOrder(decls []ir.Decl) {
	if tr.info == nil {
		return
	}
	rank := map[types.Object]int{}
	for i, in := range tr.info.InitOrder {
		for _, v := range in.Lhs {
			rank[v] = i
		}
	}
	var slots []int
	var vars []*ir.VarDecl
	for i, d := range decls {
		if vd, ok := d.(*ir.VarDecl); ok && vd.Value != nil {
			slots = append(slots, i)
			vars = append(vars, vd)
		}
	}
	sort.SliceStable(vars, func(i, j int) bool {
		return rank[tr.varObjs[vars[i]]] < rank[tr.varObjs[vars[j]]]
	})
	for k, i := range slots {
		decls[i] = vars[k]
	}
}

// transPkgVars lowers a package-level `var` declaration to one
// *ir.VarDecl per name, typed from *types.Info.
func (tr *translator) transPkgVars(d *ast.GenDecl) ([]*ir.VarDecl, error) {
	if tr.info == nil {
		return nil, fmt.Errorf("translate: package-level var needs *types.Info")
	}
	var out []*ir.VarDecl
	for _, spec := range d.Specs {
		vs := spec.(*ast.ValueSpec)
		if len(vs.Values) != 0 && len(vs.Values) != len(vs.Names) {
			return nil, fmt.Errorf("translate: package-level var initialised from a multi-value expression is not supported")
		}
		for i, name := range vs.Names {
			goName := name.Name
			if goName == "_" {
				if len(vs.Values) == 0 {
					continue // `var _ T`: nothing to evaluate
				}
				// `var _ = f()` runs f at package init for its effect:
				// a synthetic, never-read variable carries it.
				tr.blankVars++
				goName = fmt.Sprintf("gada_Blank_%d", tr.blankVars)
			}
			obj := tr.info.Defs[name]
			if obj == nil {
				return nil, fmt.Errorf("translate: package-level var %s has no type information", name.Name)
			}
			t := tr.goOneToIR(obj.Type())
			if t == nil {
				return nil, fmt.Errorf("translate: package-level var %s: unsupported type %s", name.Name, obj.Type())
			}
			vd := &ir.VarDecl{Name: goName, Type: t}
			tr.varObjs[vd] = obj
			if len(vs.Values) != 0 {
				v, err := tr.transExpr(vs.Values[i])
				if err != nil {
					return nil, err
				}
				vd.Value = v
			}
			out = append(out, vd)
		}
	}
	return out, nil
}

// transFunc produces the IR for a top-level function or method
// declaration. A method (Recv != nil) gets a non-nil Receiver naming its
// concrete type; a free function leaves Receiver nil.
func (tr *translator) transFunc(fd *ast.FuncDecl) (*ir.Function, error) {
	if fd.Body == nil {
		return nil, fmt.Errorf("translate: function %s has no body", fd.Name.Name)
	}

	fn := &ir.Function{Name: fd.Name.Name}

	if fd.Recv != nil {
		recv, err := tr.transReceiver(fd.Recv)
		if err != nil {
			return nil, err
		}
		fn.Receiver = recv
	}

	params, err := tr.transFieldList(fd.Type.Params)
	if err != nil {
		return nil, err
	}
	fn.Params = params

	results, err := tr.transFieldList(fd.Type.Results)
	if err != nil {
		return nil, err
	}
	fn.Results = results

	tr.classifyLits(fd.Body)
	if tr.info != nil {
		tr.fnStack = append(tr.fnStack, tr.newFnCtx(fd.Body))
	}
	body, err := tr.transStmtList(fd.Body.List)
	tr.fnStack = nil
	if err != nil {
		return nil, err
	}
	fn.Body = body
	return fn, nil
}

// transReceiver lowers a method's receiver field list (always exactly
// one field) to an *ir.Receiver. The receiver type is a bare named type
// `Point` (*ast.Ident) or a pointer receiver `*Point` (*ast.StarExpr
// over an Ident); the name part may be absent (`func (Point) M()`).
// Generic receivers (`Point[T]`) and any other shape reject for now.
func (tr *translator) transReceiver(fl *ast.FieldList) (*ir.Receiver, error) {
	field := fl.List[0]
	recv := &ir.Receiver{}
	if len(field.Names) > 0 {
		recv.Name = field.Names[0].Name
	}
	switch t := field.Type.(type) {
	case *ast.Ident:
		recv.Type = tr.unaliasTypeName(t)
	case *ast.StarExpr:
		id, ok := t.X.(*ast.Ident)
		if !ok {
			return nil, fmt.Errorf(
				"translate: unsupported pointer receiver type %T", t.X)
		}
		recv.Type = tr.unaliasTypeName(id)
		recv.Pointer = true
	default:
		return nil, fmt.Errorf("translate: unsupported receiver type %T", field.Type)
	}
	return recv, nil
}

// transFieldList expands a Go FieldList (which groups parameters by
// shared type) into the IR's flat per-name list. Unnamed fields,
// e.g. `func f() int`, become a single Param with Name == "".
func (tr *translator) transFieldList(fl *ast.FieldList) ([]*ir.Param, error) {
	if fl == nil || len(fl.List) == 0 {
		return nil, nil
	}
	var out []*ir.Param
	for _, field := range fl.List {
		t, err := tr.transType(field.Type)
		if err != nil {
			return nil, err
		}
		if len(field.Names) == 0 {
			out = append(out, &ir.Param{Name: "", Type: t})
			continue
		}
		for _, n := range field.Names {
			out = append(out, &ir.Param{Name: n.Name, Type: t})
		}
	}
	return out, nil
}

// transType maps the recognised Go type names and shapes to their IR
// counterparts. Phase 1 covered the four basic types; Phase 2 adds
// `[]T` (slice) and `map[K]V`; Phase 3 adds `chan T`. Fixed-size
// arrays (`[N]T`), named types, struct types, function types, and
// directional channel types (`chan<- T`, `<-chan T`) are deferred.
// unsupportedBuiltinType is the set of Go predeclared type names GADA
// does not yet support. They are builtins, not user-defined types, so
// transType rejects them rather than lowering them to a NamedType that
// would dangle at emit. GADA's supported scalars (int, string, bool,
// float64) are handled by transType's explicit cases and are absent
// here; every other predeclared type name is listed.
var unsupportedBuiltinType = map[string]bool{
	"float32": true, "complex64": true, "complex128": true,
	"any": true, "comparable": true,
}

// sizedIntKinds are the Go integer type names other than int and
// byte/uint8, each its own Gada.Core.Ints type (ADR-0012); rune is
// int32's alias.
var sizedIntKinds = map[string]string{
	"int8": "int8", "int16": "int16", "int32": "int32", "rune": "int32",
	"int64": "int64", "uint": "uint", "uint16": "uint16",
	"uint32": "uint32", "uint64": "uint64", "uintptr": "uintptr",
}

func (tr *translator) transType(e ast.Expr) (ir.Type, error) {
	switch t := e.(type) {
	case *ast.Ident:
		switch t.Name {
		case "int":
			return &ir.IntType{}, nil
		case "string":
			return &ir.StringType{}, nil
		case "bool":
			return &ir.BoolType{}, nil
		case "float64":
			return &ir.Float64Type{}, nil
		case "byte", "uint8":
			return &ir.ByteType{}, nil
		case "error":
			return &ir.ErrorType{}, nil
		default:
			if k, ok := sizedIntKinds[t.Name]; ok {
				return &ir.IntType{Kind: k}, nil
			}
			// A Go *predeclared* type GADA does not support (the wider
			// numerics, complex, byte/rune, error, any) is rejected here —
			// it is a builtin, not a user type. Any other identifier names
			// a type defined elsewhere in the file — a struct or interface.
			// Without *types.Info the translator does not resolve which; it
			// carries the name and the emitter resolves it against the
			// file's declarations (struct → record, interface →
			// `Name'Class`). An undefined name surfaces as a loud emit
			// error, not here.
			if unsupportedBuiltinType[t.Name] {
				return nil, fmt.Errorf("translate: unsupported type %q", t.Name)
			}
			// An alias (`type U = uint64`) denotes the very type it
			// names: lower its target, not the alias name.
			if tr.info != nil {
				if tn, ok := tr.info.Uses[t].(*types.TypeName); ok && tn.IsAlias() {
					if it := tr.goOneToIR(tn.Type()); it != nil {
						return it, nil
					}
					return nil, fmt.Errorf("translate: alias %s: unsupported target type %s", t.Name, types.Unalias(tn.Type()))
				}
			}
			return &ir.NamedType{Name: t.Name}, nil
		}
	case *ast.SelectorExpr:
		// Qualified type `pkg.T` (e.g. sync.Mutex, time.Duration):
		// carry the bare type name; the emitter qualifies it against
		// the file's stdlib imports (stdlibValueType in emit.go).
		if _, ok := t.X.(*ast.Ident); ok {
			return &ir.NamedType{Name: t.Sel.Name}, nil
		}
		return nil, fmt.Errorf("translate: unsupported qualified type expr %T", t.X)
	case *ast.ArrayType:
		if t.Len != nil {
			return nil, fmt.Errorf("translate: fixed-size array types not supported in Phase 2")
		}
		elem, err := tr.transType(t.Elt)
		if err != nil {
			return nil, err
		}
		return &ir.SliceType{Elem: elem}, nil
	case *ast.StarExpr:
		// `*T` (Phase 7: stdlib pointer types like *http.Request).
		elem, err := tr.transType(t.X)
		if err != nil {
			return nil, err
		}
		return &ir.PointerType{Elem: elem}, nil
	case *ast.MapType:
		k, err := tr.transType(t.Key)
		if err != nil {
			return nil, err
		}
		v, err := tr.transType(t.Value)
		if err != nil {
			return nil, err
		}
		return &ir.MapType{Key: k, Value: v}, nil
	case *ast.ChanType:
		// Phase 3 supports only bidirectional `chan T`; Go's directional
		// `chan<- T` and `<-chan T` (Dir != SEND|RECV) are deferred until
		// the runtime gets dedicated send-only / recv-only subtypes.
		// `ast.SEND | ast.RECV` is the bidirectional bitmask.
		if t.Dir != ast.SEND|ast.RECV {
			return nil, fmt.Errorf("translate: directional channel types (chan<-, <-chan) not supported in Phase 3")
		}
		elem, err := tr.transType(t.Value)
		if err != nil {
			return nil, err
		}
		return &ir.ChanType{Elem: elem}, nil
	case *ast.StructType:
		return tr.transStructType(t)
	case *ast.InterfaceType:
		return tr.transInterfaceType(t)
	case *ast.FuncType:
		// A func type means func values, which can escape: they need
		// the closure-object representation (ADR-0013 decision 3).
		return nil, fmt.Errorf("translate: unsupported type expr %T: func type `%s` (func values are not supported yet; %s)", e, types.ExprString(t), escapingItem)
	default:
		return nil, fmt.Errorf("translate: unsupported type expr %T", e)
	}
}

// transInterfaceType builds an *ir.InterfaceType from a Go interface
// type's method list. Each method field carries one name and an
// *ast.FuncType signature, lowered via transFieldList (the same params /
// results expansion functions use). The empty `interface{}` (Go's `any`)
// yields an InterfaceType with no methods. Embedded interfaces (a field
// with no names — the interface is named by its type) are rejected: they
// need method-set flattening, which is out of scope here.
func (tr *translator) transInterfaceType(t *ast.InterfaceType) (ir.Type, error) {
	it := &ir.InterfaceType{}
	if t.Methods == nil {
		return it, nil
	}
	for _, field := range t.Methods.List {
		if len(field.Names) == 0 {
			return nil, fmt.Errorf("translate: embedded interfaces not supported")
		}
		ft, ok := field.Type.(*ast.FuncType)
		if !ok {
			return nil, fmt.Errorf(
				"translate: interface method %q has unexpected type %T",
				field.Names[0].Name, field.Type)
		}
		params, err := tr.transFieldList(ft.Params)
		if err != nil {
			return nil, err
		}
		results, err := tr.transFieldList(ft.Results)
		if err != nil {
			return nil, err
		}
		for _, name := range field.Names {
			it.Methods = append(it.Methods,
				&ir.MethodSig{Name: name.Name, Params: params, Results: results})
		}
	}
	return it, nil
}

// transStructType builds an *ir.StructType from a Go struct type's
// field list. A field group like `X, Y int` expands to one
// StructField per name (source order preserved). Anonymous / embedded
// fields (no names) are rejected — they need the promoted-field /
// embedding machinery, which is out of scope here.
func (tr *translator) transStructType(t *ast.StructType) (ir.Type, error) {
	st := &ir.StructType{}
	// Fields is non-nil for any parser-produced struct type (even
	// `struct{}` yields an empty-but-non-nil FieldList), but guard it so
	// a hand-built or error-recovered AST node can't nil-deref here.
	if t.Fields == nil {
		return st, nil
	}
	for _, field := range t.Fields.List {
		if len(field.Names) == 0 {
			return nil, fmt.Errorf("translate: embedded/anonymous struct fields not supported")
		}
		ft, err := tr.transType(field.Type)
		if err != nil {
			return nil, err
		}
		for _, name := range field.Names {
			st.Fields = append(st.Fields,
				&ir.StructField{Name: name.Name, Type: ft})
		}
	}
	return st, nil
}

// transTypeDecl lowers one `type N <underlying>` spec to an
// *ir.TypeDecl. The underlying runs through transType, so `type Point
// struct { ... }`, `type Celsius float64`, `type Buf []byte`, etc. all
// work; an unsupported underlying (interface, func, …) rejects there
// with a clear "unsupported type" error rather than dropping silently.
func (tr *translator) transTypeDecl(spec *ast.TypeSpec) (*ir.TypeDecl, error) {
	if spec.Assign.IsValid() {
		// An alias declares no new type: every use of the alias
		// lowers to its target (transType, goOneToIR), so nothing is
		// emitted for the declaration. Its target must still lower.
		if _, err := tr.transType(spec.Type); err != nil {
			return nil, err
		}
		return nil, nil
	}
	underlying, err := tr.transType(spec.Type)
	if err != nil {
		return nil, err
	}
	if kind, ok := definedIntKind(underlying); ok {
		// The emitter has no Ada type for a defined integer type: its
		// uses would take Go int's (a constant initialiser declares
		// a Gada.Core.Ints.Int that wraps at the wrong width) or fail
		// elsewhere. Reject it here, loudly, until defined integer
		// types are lowered.
		return nil, fmt.Errorf("translate: type %s %s: a defined type over %s is not supported yet, only over int (roadmap/09-language-completeness.md, numeric-types item, defined integer types)",
			spec.Name.Name, kind, kind)
	}
	return &ir.TypeDecl{Name: spec.Name.Name, Underlying: underlying}, nil
}

// definedIntKind reports the Go spelling of an integer underlying type
// other than int (the sized and unsigned kinds, byte/uint8).
func definedIntKind(t ir.Type) (string, bool) {
	switch t := t.(type) {
	case *ir.IntType:
		if t.Kind != "" {
			return t.Kind, true
		}
	case *ir.ByteType:
		return "byte", true
	}
	return "", false
}

// builtinNames is the closed set of Go predeclared functions Phase 2's
// translate layer recognises. A bare-identifier call whose Fun.Name
// matches one of these becomes an *ir.BuiltinCall instead of *ir.Call,
// so the emitter can dispatch by name. The set widens with each Go
// builtin Phase 2+ supports; staying explicit keeps a future Go-source
// shadowing pun (e.g. `len := 1; _ = len(xs)`) from silently miscoding.
var builtinNames = map[string]bool{
	"append":  true,
	"cap":     true,
	"len":     true,
	"delete":  true,
	"panic":   true,
	"recover": true,
	"close":   true,
	"string":  true, // conversion string(x), e.g. string([]byte)
}

// --- statements -----------------------------------------------------------

func (tr *translator) transStmtList(stmts []ast.Stmt) ([]ir.Stmt, error) {
	if len(stmts) == 0 {
		return nil, nil
	}
	out := make([]ir.Stmt, 0, len(stmts))
	for _, s := range stmts {
		ts, err := tr.transStmt(s)
		if err != nil {
			return nil, err
		}
		if ts == nil {
			// A declaration that lowers to nothing (local const).
			continue
		}
		out = append(out, ts)
	}
	return out, nil
}

func (tr *translator) transStmt(s ast.Stmt) (ir.Stmt, error) {
	switch s := s.(type) {
	case *ast.AssignStmt:
		return tr.transAssign(s)
	case *ast.IncDecStmt:
		return tr.transIncDec(s)
	case *ast.IfStmt:
		return tr.transIf(s)
	case *ast.ForStmt:
		return tr.transFor(s)
	case *ast.RangeStmt:
		return tr.transRange(s)
	case *ast.BranchStmt:
		return tr.transBranch(s)
	case *ast.DeferStmt:
		return tr.transDefer(s)
	case *ast.GoStmt:
		return tr.transGo(s)
	case *ast.SelectStmt:
		return tr.transSelect(s)
	case *ast.TypeSwitchStmt:
		return tr.transTypeSwitch(s)
	case *ast.SendStmt:
		return tr.transSend(s)
	case *ast.ReturnStmt:
		return tr.transReturn(s)
	case *ast.ExprStmt:
		return tr.transExprStmt(s)
	case *ast.DeclStmt:
		return tr.transDeclStmt(s)
	default:
		return nil, fmt.Errorf("translate: unsupported stmt %T", s)
	}
}

// transDeclStmt handles a no-initializer `var x T` inside a function
// body (the only DeclStmt shape Phase 6 needs — e.g. `var mu
// sync.Mutex`). It becomes a defining Assign whose RHS is a ZeroVal
// carrying the translated type, so the emitter's head-of-body define
// machinery declares `X : T;` bare.
func (tr *translator) transDeclStmt(s *ast.DeclStmt) (ir.Stmt, error) {
	gd, ok := s.Decl.(*ast.GenDecl)
	if ok && gd.Tok == token.CONST && tr.info != nil {
		// Local constants: every use is inlined (constLit), so the
		// declaration itself lowers to no statement.
		return nil, nil
	}
	if !ok || gd.Tok != token.VAR {
		return nil, fmt.Errorf("translate: unsupported DeclStmt (only var, and const with type information)")
	}
	if len(gd.Specs) != 1 {
		return nil, fmt.Errorf("translate: multi-spec var decl not supported")
	}
	vs, ok := gd.Specs[0].(*ast.ValueSpec)
	if !ok {
		return nil, fmt.Errorf("translate: unsupported var spec %T", gd.Specs[0])
	}
	if len(vs.Values) != 0 {
		// `var a = 1` is legal Go and equivalent to `a := 1`:
		// lower it to a normal defining assign.
		if len(vs.Names) != 1 || len(vs.Values) != 1 {
			return nil, fmt.Errorf("translate: multi-name/multi-value var decl not supported")
		}
		rhs, err := tr.transExpr(vs.Values[0])
		if err != nil {
			return nil, err
		}
		// Types carries the declared type: `var u uint = 3` folds its
		// RHS to a bare literal, which alone would read as int.
		return &ir.Assign{
			LHS:    []ir.Expr{&ir.Ident{Name: vs.Names[0].Name}},
			Define: true,
			RHS:    []ir.Expr{rhs},
			Types:  tr.defineTypes([]ast.Expr{vs.Names[0]}),
		}, nil
	}
	if len(vs.Names) != 1 {
		return nil, fmt.Errorf("translate: multi-name var decl not supported")
	}
	t, err := tr.transType(vs.Type)
	if err != nil {
		return nil, err
	}
	return &ir.Assign{
		LHS:    []ir.Expr{&ir.Ident{Name: vs.Names[0].Name}},
		Define: true,
		RHS:    []ir.Expr{&ir.ZeroVal{Type: t}},
	}, nil
}

// transRange handles `for k, v := range x { ... }` plus the elided
// shapes `for k := range x`, `for k, _ := range x`, and `for range x`.
// The blank identifier (`_`) and the absent-name case both decode to
// an empty Name on the IR side.
func (tr *translator) transRange(s *ast.RangeStmt) (*ir.RangeStmt, error) {
	if s.Tok != token.ASSIGN && s.Tok != token.DEFINE && s.Tok != token.ILLEGAL {
		return nil, fmt.Errorf("translate: unsupported range token %s", s.Tok)
	}
	keyName, err := identNameOrBlank(s.Key)
	if err != nil {
		return nil, err
	}
	valueName, err := identNameOrBlank(s.Value)
	if err != nil {
		return nil, err
	}
	x, err := tr.transExpr(s.X)
	if err != nil {
		return nil, err
	}
	body, err := tr.transStmtList(s.Body.List)
	if err != nil {
		return nil, err
	}
	return &ir.RangeStmt{
		KeyName:   keyName,
		ValueName: valueName,
		Define:    s.Tok == token.DEFINE,
		X:         x,
		XType:     tr.rangeXType(s.X),
		Body:      body,
	}, nil
}

// rangeXType resolves the Go type of a range expression for the
// emitter's choice of iteration shape. Untyped constants (`range 10`,
// `range "abc"`) take their default type; nil without type info or
// for a type the IR does not model.
func (tr *translator) rangeXType(x ast.Expr) ir.Type {
	if tr.info == nil {
		return nil
	}
	t := tr.info.TypeOf(x)
	if t == nil {
		return nil
	}
	if b, ok := t.Underlying().(*types.Basic); ok {
		switch {
		case b.Kind() == types.UntypedInt:
			return &ir.IntType{}
		case b.Info()&types.IsInteger != 0:
			// A defined type over an integer (`type Num int`) ranges
			// as its underlying kind.
			return tr.goOneToIR(b)
		case b.Info()&types.IsString != 0:
			return &ir.StringType{}
		}
	}
	return tr.goOneToIR(t)
}

// transBranch lowers `break` and `continue` (bare: the innermost
// loop). Labelled forms, goto and fallthrough belong to the
// control-flow item (roadmap/09-language-completeness.md).
func (tr *translator) transBranch(s *ast.BranchStmt) (*ir.Branch, error) {
	if s.Tok != token.BREAK && s.Tok != token.CONTINUE {
		return nil, fmt.Errorf("translate: %s is not supported yet (roadmap/09-language-completeness.md, control-flow item)", s.Tok)
	}
	if s.Label != nil {
		return nil, fmt.Errorf("translate: labelled %s is not supported yet (roadmap/09-language-completeness.md, control-flow item)", s.Tok)
	}
	return &ir.Branch{Tok: s.Tok.String()}, nil
}

// transDefer handles `defer f(args)`. The Go AST's `*ast.DeferStmt`
// holds a single `*ast.CallExpr`; we lower it to either an
// `*ir.BuiltinCall` (for `defer panic(x)` — unusual but legal) or
// the general `*ir.Call`. Both implement Stmt and so satisfy the
// IR `DeferStmt.Call Stmt` field. Other defer-able shapes (method
// values, function literals) re-route through transExpr's standard
// dispatch and surface the usual unsupported errors at the right
// failure axis.
func (tr *translator) transDefer(s *ast.DeferStmt) (*ir.DeferStmt, error) {
	if b, ok, err := tr.tryBuiltinCall(s.Call); err != nil {
		return nil, err
	} else if ok {
		return &ir.DeferStmt{Call: b, ArgTypes: tr.argTypes(s.Call)}, nil
	}
	c, err := tr.transCall(s.Call)
	if err != nil {
		return nil, err
	}
	locals, err := tr.deferLocals(s.Call)
	if err != nil {
		return nil, err
	}
	return &ir.DeferStmt{Call: c, ArgTypes: tr.argTypes(s.Call), Locals: locals}, nil
}

// argTypes is the IR type of each argument of c (nil without info).
func (tr *translator) argTypes(c *ast.CallExpr) []ir.Type {
	if tr.info == nil {
		return nil
	}
	out := make([]ir.Type, len(c.Args))
	for i, a := range c.Args {
		out[i] = tr.typeOf(a)
	}
	return out
}

// transGo handles `go f(args)`. Mirrors transDefer — the Go AST's
// `*ast.GoStmt` carries a single `*ast.CallExpr`, lowered through
// the same builtin-vs-general split. `go panic(x)` and `go recover()`
// are rejected by the Go compiler at semantic analysis (gc emits
// `go discards result of recover()` / parser-level for panic),
// but the parser still produces the AST shape; widening Call to
// Stmt keeps the IR symmetrical with DeferStmt and lets the emit
// layer surface the rejection on the right axis (the Phase 3
// emit's GoStmt handler refuses BuiltinCall payloads).
func (tr *translator) transGo(s *ast.GoStmt) (*ir.GoStmt, error) {
	if b, ok, err := tr.tryBuiltinCall(s.Call); err != nil {
		return nil, err
	} else if ok {
		return &ir.GoStmt{Call: b}, nil
	}
	c, err := tr.transCall(s.Call)
	if err != nil {
		return nil, err
	}
	return &ir.GoStmt{Call: c}, nil
}

// transSend handles Go's `c <- v` SendStmt. The Go AST keeps SendStmt
// at statement position (it is not an expression), so the IR mirrors
// the constraint with `*ir.ChanSend` (also Stmt-only). Both sides
// route through the standard expression translator: Chan is typically
// an Ident — emit's chanPkgForExpr only resolves bare-ident chans for
// now, and a non-Ident chan operand here would still translate fine,
// just to be rejected with a clear unsupported-shape error in emit.
// We do not attempt to type-check that Chan resolves to a `chan T` at
// translate time; the next phase's *types.Info plumbing will gate
// that, and rejecting earlier here would make the error path surface
// as "unsupported stmt" instead of the more useful emit-side message.
func (tr *translator) transSend(s *ast.SendStmt) (*ir.ChanSend, error) {
	ch, err := tr.transExpr(s.Chan)
	if err != nil {
		return nil, err
	}
	v, err := tr.transExpr(s.Value)
	if err != nil {
		return nil, err
	}
	return &ir.ChanSend{Chan: ch, Value: v}, nil
}

// transSelect lowers Go's `select { case … }` statement. Each
// `*ast.CommClause` becomes one `ir.SelectCase`, classified by the
// shape of its `Comm` slot:
//
//   - `Comm == nil`                            → SelectCaseDefault
//   - `*ast.SendStmt{Chan, Value}`             → SelectCaseSend
//   - `*ast.AssignStmt{Tok:DEFINE, LHS, RHS:[<-c]}` → SelectCaseRecv with
//     ValueLHS (and OKLHS when len(LHS)==2)
//   - `*ast.ExprStmt{X:UnaryExpr{Op:ARROW}}`   → SelectCaseRecv with
//     empty ValueLHS / OKLHS (drain shape)
//
// `=`-form (assigning to an outer-scope variable) is rejected
// explicitly: v1's emit hoists Recv-bound names into the per-branch
// `declare` scope, which only matches the `:=` semantics. The same
// constraint as the head-of-body recv lowerings; `=` shapes can land
// once we have *types.Info to resolve outer-scope names.
//
// transSelect does not enforce single-Element_Type across cases —
// that constraint lives at the emit boundary (where the per-T
// `Selectors_Of_<T>` instantiation is selected), so a future
// type-erased select can lift it without changing translate.
func (tr *translator) transSelect(s *ast.SelectStmt) (*ir.SelectStmt, error) {
	// Go's parser populates SelectStmt.Body.List exclusively with
	// *ast.CommClause entries — a non-CommClause would be a parser
	// invariant violation, not a translatable input. We type-assert
	// directly without a fallback for that reason.
	cases := make([]*ir.SelectCase, 0, len(s.Body.List))
	for _, raw := range s.Body.List {
		clause := raw.(*ast.CommClause)
		body, err := tr.transStmtList(clause.Body)
		if err != nil {
			return nil, err
		}
		c, err := tr.transSelectCommClauseHead(clause.Comm, body)
		if err != nil {
			return nil, err
		}
		cases = append(cases, c)
	}
	return &ir.SelectStmt{Cases: cases}, nil
}

// transSelectCommClauseHead classifies one CommClause's `Comm` field
// (the `case <stuff>:` line). Split out so transSelect's loop stays
// readable and the per-shape error messages stay close to the
// pattern that produced them.
func (tr *translator) transSelectCommClauseHead(comm ast.Stmt, body []ir.Stmt) (*ir.SelectCase, error) {
	if comm == nil {
		return &ir.SelectCase{Kind: ir.SelectCaseDefault, Body: body}, nil
	}
	switch c := comm.(type) {
	case *ast.SendStmt:
		ch, err := tr.transExpr(c.Chan)
		if err != nil {
			return nil, err
		}
		v, err := tr.transExpr(c.Value)
		if err != nil {
			return nil, err
		}
		return &ir.SelectCase{
			Kind:  ir.SelectCaseSend,
			Chan:  ch,
			Value: v,
			Body:  body,
		}, nil
	case *ast.AssignStmt:
		if c.Tok != token.DEFINE {
			return nil, fmt.Errorf("translate: select recv case must use `:=` not `=` in v1 (assign-to-outer-scope arrives with type-info plumbing)")
		}
		// Go's parser guarantees exactly 1 Rhs and 1 or 2 Lhs in a
		// CommClause AssignStmt (the grammar for `case A := <-C:` /
		// `case A, B := <-C:`); a malformed shape would be a parser
		// bug, not a translatable input. We index Rhs[0] / Lhs[0] /
		// Lhs[1] directly without defensive bounds checks for that
		// reason — keeping the code honest about what the upstream
		// guarantees rather than papering over impossible inputs.
		recv, ok := c.Rhs[0].(*ast.UnaryExpr)
		if !ok || recv.Op != token.ARROW {
			return nil, fmt.Errorf("translate: select recv case rhs must be `<-c`, got %T", c.Rhs[0])
		}
		ch, err := tr.transExpr(recv.X)
		if err != nil {
			return nil, err
		}
		// Same parser-invariant for identNameOrBlank: `:=` lhs only
		// admits Ident (or `_`) at parse time, so the helper cannot
		// fail here. Threading the err through would add a branch
		// neither valid Go nor invalid Go can reach.
		valueLHS, _ := identNameOrBlank(c.Lhs[0])
		var okLHS string
		if len(c.Lhs) == 2 {
			okLHS, _ = identNameOrBlank(c.Lhs[1])
		}
		return &ir.SelectCase{
			Kind:     ir.SelectCaseRecv,
			Chan:     ch,
			ValueLHS: valueLHS,
			OKLHS:    okLHS,
			Body:     body,
		}, nil
	case *ast.ExprStmt:
		// Drain shape: `case <-c:` with no LHS binding. The runtime's
		// Recv_Op handles this via Recv_V_Out / Recv_OK_Out being null.
		recv, ok := c.X.(*ast.UnaryExpr)
		if !ok || recv.Op != token.ARROW {
			return nil, fmt.Errorf("translate: select drain case must be `case <-c:`, got %T", c.X)
		}
		ch, err := tr.transExpr(recv.X)
		if err != nil {
			return nil, err
		}
		return &ir.SelectCase{
			Kind: ir.SelectCaseRecv,
			Chan: ch,
			Body: body,
		}, nil
	default:
		return nil, fmt.Errorf("translate: unsupported select case shape %T", comm)
	}
}

// identNameOrBlank extracts a bare identifier name from a Go AST
// expression, treating nil and the blank `_` identifier identically
// (both lower to an empty IR name). Anything more complex — selector
// chains, index expressions — is rejected because Go's range syntax
// only ever binds bare identifiers as the key/value receivers.
func identNameOrBlank(e ast.Expr) (string, error) {
	if e == nil {
		return "", nil
	}
	id, ok := e.(*ast.Ident)
	if !ok {
		return "", fmt.Errorf("translate: range key/value must be an identifier (got %T)", e)
	}
	if id.Name == "_" {
		return "", nil
	}
	return id.Name, nil
}

// compoundOps maps each of Go's eleven `op=` assignment tokens to the
// binary operator it applies.
var compoundOps = map[token.Token]string{
	token.ADD_ASSIGN:     "+",
	token.SUB_ASSIGN:     "-",
	token.MUL_ASSIGN:     "*",
	token.QUO_ASSIGN:     "/",
	token.REM_ASSIGN:     "%",
	token.AND_ASSIGN:     "&",
	token.OR_ASSIGN:      "|",
	token.XOR_ASSIGN:     "^",
	token.SHL_ASSIGN:     "<<",
	token.SHR_ASSIGN:     ">>",
	token.AND_NOT_ASSIGN: "&^",
}

// transIncDec lowers `x++` / `x--` to the plain assignment
// `x = x + 1` / `x = x - 1`. The operand is translated twice so the
// LHS and the RHS operand are distinct IR nodes. Go evaluates the
// operand's index/selector sub-expressions once; re-evaluating them is
// only observable when they have side effects (`a[f()]++`), which the
// translator rejects rather than silently double-calling.
func (tr *translator) transIncDec(s *ast.IncDecStmt) (*ir.Assign, error) {
	op := "+"
	if s.Tok == token.DEC {
		op = "-"
	}
	one := &ir.Lit{Kind: ir.LitInt, Value: "1"}
	if tr.isFloat(s.X) {
		one = &ir.Lit{Kind: ir.LitFloat, Value: "1.0"}
	}
	return tr.selfOpAssign(s.X, op, one)
}

// selfOpAssign builds `lhs = lhs op rhs` for `x++` and `x op= y`.
func (tr *translator) selfOpAssign(x ast.Expr, op string, rhs ir.Expr) (*ir.Assign, error) {
	if hasCall(x) {
		return nil, fmt.Errorf("translate: %s-assignment to an operand containing a call is not supported (the operand would be evaluated twice)", op)
	}
	lhs, err := tr.transExpr(x)
	if err != nil {
		return nil, err
	}
	operand, err := tr.transExpr(x)
	if err != nil {
		return nil, err
	}
	return &ir.Assign{
		LHS: []ir.Expr{lhs},
		RHS: []ir.Expr{&ir.BinOp{Op: op, X: operand, Y: rhs, Type: tr.typeOf(x)}},
	}, nil
}

// typeOf is the IR type *types.Info gives e (nil without info or for
// a type the IR does not model).
func (tr *translator) typeOf(e ast.Expr) ir.Type {
	if tr.info == nil {
		return nil
	}
	t := tr.info.TypeOf(e)
	if t == nil {
		return nil
	}
	return tr.goOneToIR(t)
}

// defineTypes resolves, for a `:=` LHS, the Go type of each name the
// statement declares (nil for `_` and for re-assigned names).
func (tr *translator) defineTypes(lhs []ast.Expr) []ir.Type {
	if tr.info == nil {
		return nil
	}
	out := make([]ir.Type, len(lhs))
	found := false
	for i, l := range lhs {
		id, ok := l.(*ast.Ident)
		if !ok || id.Name == "_" {
			continue
		}
		if obj := tr.info.Defs[id]; obj != nil {
			out[i] = tr.goOneToIR(obj.Type())
			found = found || out[i] != nil
		}
	}
	if !found {
		return nil
	}
	return out
}

// redeclared marks the targets of a `:=` that re-assign an existing
// variable instead of declaring one (*types.Info records no
// definition for them). Nil when there is none or info is absent.
func (tr *translator) redeclared(lhs []ast.Expr) []bool {
	if tr.info == nil {
		return nil
	}
	var out []bool
	for i, l := range lhs {
		id, ok := l.(*ast.Ident)
		if !ok || id.Name == "_" || tr.info.Defs[id] != nil {
			continue
		}
		if out == nil {
			out = make([]bool, len(lhs))
		}
		out[i] = true
	}
	return out
}

// isBlank reports whether e is the blank identifier `_`.
func isBlank(e ast.Expr) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == "_"
}

// hasCall reports whether e contains a call expression anywhere.
func hasCall(e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		if _, ok := n.(*ast.CallExpr); ok {
			found = true
		}
		return !found
	})
	return found
}

// isFloat reports whether *types.Info types e as a floating-point
// value (false without info).
func (tr *translator) isFloat(e ast.Expr) bool {
	if tr.info == nil {
		return false
	}
	t := tr.info.TypeOf(e)
	if t == nil {
		return false
	}
	b, ok := t.Underlying().(*types.Basic)
	return ok && b.Info()&types.IsFloat != 0
}

func (tr *translator) transAssign(s *ast.AssignStmt) (*ir.Assign, error) {
	if op, ok := compoundOps[s.Tok]; ok {
		if len(s.Lhs) != 1 || len(s.Rhs) != 1 {
			return nil, fmt.Errorf("translate: %s needs exactly one operand on each side", s.Tok)
		}
		rhs, err := tr.transExpr(s.Rhs[0])
		if err != nil {
			return nil, err
		}
		a, err := tr.selfOpAssign(s.Lhs[0], op, rhs)
		if err == nil && (op == "<<" || op == ">>") {
			a.RHS[0].(*ir.BinOp).CountType = tr.typeOf(s.Rhs[0])
		}
		return a, err
	}
	if s.Tok != token.ASSIGN && s.Tok != token.DEFINE {
		return nil, fmt.Errorf("translate: unsupported assign token %s", s.Tok)
	}
	lhs, err := tr.transExprList(s.Lhs)
	if err != nil {
		return nil, err
	}
	rhs, err := tr.transExprList(s.Rhs)
	if err != nil {
		return nil, err
	}
	// Comma-ok forms: `v, ok := <-c` and `v, ok := x.(T)` are the
	// two Go-level 2-LHS-1-RHS shapes that a single ChanRecv /
	// TypeAssert satisfies. Flip CommaOK on the node so emit picks
	// the OK-visible lowering (Phase 3 sub-item e; Phase 4 item 6b).
	// Other 2-LHS-1-RHS shapes (multi-return calls) still fall
	// through to emit's existing rejection.
	if len(lhs) == 2 && len(rhs) == 1 {
		switch r := rhs[0].(type) {
		case *ir.ChanRecv:
			r.CommaOK = true
		case *ir.TypeAssert:
			r.CommaOK = true
		}
	}
	a := &ir.Assign{LHS: lhs, Define: s.Tok == token.DEFINE, RHS: rhs}
	if a.Define {
		a.Types = tr.defineTypes(s.Lhs)
		a.Redeclared = tr.redeclared(s.Lhs)
	} else if len(s.Lhs) == 1 && len(s.Rhs) == 1 && isBlank(s.Lhs[0]) {
		// `_ = expr`: the emitter declares a throw-away object of the
		// value's type to evaluate expr.
		if t := tr.typeOf(s.Rhs[0]); t != nil {
			a.Types = []ir.Type{t}
		}
	} else if len(s.Lhs) > 1 && len(s.Lhs) == len(s.Rhs) {
		// Parallel `x, y = a, b`: the emitter evaluates every operand
		// into a temp of the operand's type before assigning.
		a.Types = make([]ir.Type, len(s.Rhs))
		for i, r := range s.Rhs {
			a.Types[i] = tr.typeOf(r)
		}
	}
	return a, nil
}

func (tr *translator) transIf(s *ast.IfStmt) (*ir.If, error) {
	var init ir.Stmt
	if s.Init != nil {
		var err error
		init, err = tr.transStmt(s.Init)
		if err != nil {
			return nil, err
		}
	}
	cond, err := tr.transExpr(s.Cond)
	if err != nil {
		return nil, err
	}
	then, err := tr.transStmtList(s.Body.List)
	if err != nil {
		return nil, err
	}

	var els []ir.Stmt
	switch e := s.Else.(type) {
	case nil:
		els = nil
	case *ast.BlockStmt:
		els, err = tr.transStmtList(e.List)
		if err != nil {
			return nil, err
		}
	case *ast.IfStmt:
		nested, nerr := tr.transIf(e)
		if nerr != nil {
			return nil, nerr
		}
		els = []ir.Stmt{nested}
	default:
		return nil, fmt.Errorf("translate: unsupported else %T", e)
	}
	return &ir.If{Init: init, Cond: cond, Then: then, Else: els}, nil
}

func (tr *translator) transFor(s *ast.ForStmt) (*ir.For, error) {
	var init ir.Stmt
	var cond ir.Expr
	var post ir.Stmt
	var err error
	if s.Init != nil {
		init, err = tr.transStmt(s.Init)
		if err != nil {
			return nil, err
		}
	}
	if s.Cond != nil {
		cond, err = tr.transExpr(s.Cond)
		if err != nil {
			return nil, err
		}
	}
	if s.Post != nil {
		post, err = tr.transStmt(s.Post)
		if err != nil {
			return nil, err
		}
	}
	body, err := tr.transStmtList(s.Body.List)
	if err != nil {
		return nil, err
	}
	return &ir.For{Init: init, Cond: cond, Post: post, Body: body}, nil
}

func (tr *translator) transReturn(s *ast.ReturnStmt) (*ir.Return, error) {
	results, err := tr.transExprList(s.Results)
	if err != nil {
		return nil, err
	}
	return &ir.Return{Results: results}, nil
}

// transExprStmt narrows an *ast.ExprStmt into either the IR's Call
// (when the wrapped expression is a function call — by far the
// common case for the corpus, e.g. `fmt.Println(...)`), an
// *ir.BuiltinCall (when the call's Fun is a recognised Go predeclared
// identifier — `panic("boom")` is the Phase 2 driver), or the more
// general ir.ExprStmt wrapper.
func (tr *translator) transExprStmt(s *ast.ExprStmt) (ir.Stmt, error) {
	if call, ok := s.X.(*ast.CallExpr); ok {
		if b, ok, err := tr.tryBuiltinCall(call); err != nil {
			return nil, err
		} else if ok {
			return b, nil
		}
		return tr.transCall(call)
	}
	x, err := tr.transExpr(s.X)
	if err != nil {
		return nil, err
	}
	return &ir.ExprStmt{X: x}, nil
}

// tryBuiltinCall returns (b, true, nil) iff c is a call to one of the
// recognised Go predeclared identifiers. Returns (nil, false, nil)
// for non-builtin calls so the caller falls through to its general
// path; an error iff arg translation fails.
//
// The detection is name-based and shadowing-aware only by accident:
// if a user's local `len := 1` is later called, this still routes to
// BuiltinCall — Phase 2 accepts that. Real disambiguation needs
// *types.Info, which the translator does not yet plumb through.
// tryMakeChan returns (mc, true, nil) iff c is `make (chan T, …)`.
// Returns (nil, false, nil) for non-make calls or `make` calls whose
// first argument is not a chan type (slice / map / future array
// `make` shapes are not yet supported and fall through to other
// paths). An error iff the chan type or capacity arg fails to
// translate.
//
// `make` is special-cased here rather than added to `builtinNames`
// because its first argument is a *type* expression — a shape
// `tryBuiltinCall` cannot handle without losing the type/value
// distinction needed by the emit-side `Channels_Of_<T>` instantiation.
func (tr *translator) tryMakeChan(c *ast.CallExpr) (*ir.MakeChan, bool, error) {
	id, ok := c.Fun.(*ast.Ident)
	if !ok || id.Name != "make" {
		return nil, false, nil
	}
	if len(c.Args) < 1 {
		return nil, false, fmt.Errorf("translate: make requires at least one argument")
	}
	chanT, isChan := c.Args[0].(*ast.ChanType)
	if !isChan {
		// Slice/map/array `make` shapes fall through; current corpus
		// builds slices via composite literals so this path is unused
		// today.
		return nil, false, nil
	}
	elem, err := tr.transType(chanT)
	if err != nil {
		return nil, false, err
	}
	mc := &ir.MakeChan{Elem: elem.(*ir.ChanType).Elem}
	switch len(c.Args) {
	case 1:
		// `make (chan T)` — unbuffered. Capacity stays nil; emit
		// lowers to Bounded.Make (1) per the runtime spec.
	case 2:
		capacity, err := tr.transExpr(c.Args[1])
		if err != nil {
			return nil, false, err
		}
		mc.Capacity = capacity
	default:
		return nil, false, fmt.Errorf("translate: make (chan T, ...) takes at most 2 arguments, got %d", len(c.Args))
	}
	return mc, true, nil
}

// tryMakeSlice returns (ms, true, nil) iff c is `make ([]T, N)` or
// `make ([]T)`. Maps/arrays/other make shapes fall through (false).
func (tr *translator) tryMakeSlice(c *ast.CallExpr) (*ir.MakeSlice, bool, error) {
	id, ok := c.Fun.(*ast.Ident)
	if !ok || id.Name != "make" {
		return nil, false, nil
	}
	if len(c.Args) < 1 || len(c.Args) > 2 {
		return nil, false, nil
	}
	arr, isArr := c.Args[0].(*ast.ArrayType)
	if !isArr || arr.Len != nil {
		return nil, false, nil
	}
	elem, err := tr.transType(arr.Elt)
	if err != nil {
		return nil, false, err
	}
	ms := &ir.MakeSlice{Elem: elem}
	if len(c.Args) == 2 {
		ln, err := tr.transExpr(c.Args[1])
		if err != nil {
			return nil, false, err
		}
		ms.Len = ln
	}
	return ms, true, nil
}

func (tr *translator) tryBuiltinCall(c *ast.CallExpr) (*ir.BuiltinCall, bool, error) {
	id, ok := c.Fun.(*ast.Ident)
	if !ok || !builtinNames[id.Name] {
		return nil, false, nil
	}
	args, err := tr.transExprList(c.Args)
	if err != nil {
		return nil, false, err
	}
	if id.Name == "panic" && len(args) == 1 {
		// panic's parameter is `any`: the argument converts to it.
		args[0] = tr.boxAny(c.Args[0], args[0])
	}
	return &ir.BuiltinCall{Name: id.Name, Args: args}, true, nil
}

// boxAny wraps x, the translation of e, in the implicit conversion to
// `any` (*ir.Convert to AnyType) that Go applies where a value of a
// concrete type — or an error value — meets the empty interface: a
// panic argument, a comparison with an `any` operand. An `any`
// operand stays as is, and so does untyped nil (the emitter knows nil
// against `any`). Without type info x is returned unchanged.
func (tr *translator) boxAny(e ast.Expr, x ir.Expr) ir.Expr {
	if tr.info == nil {
		return x
	}
	t := tr.info.TypeOf(e)
	if t == nil || isUntypedNil(t) || isEmptyInterface(t) {
		return x
	}
	return &ir.Convert{X: x, To: &ir.AnyType{}, From: tr.goOneToIR(t)}
}

// isEmptyInterface reports whether t is Go's `any` / `interface{}`
// (not a named type over it, which keeps its own name).
func isEmptyInterface(t types.Type) bool {
	it, ok := types.Unalias(t).(*types.Interface)
	return ok && it.Empty()
}

// isUntypedNil reports whether t is the type of the predeclared nil.
func isUntypedNil(t types.Type) bool {
	b, ok := t.(*types.Basic)
	return ok && b.Kind() == types.UntypedNil
}

// transTypeAssert lowers a Go type assertion `x.(T)` to an *ir.TypeAssert.
// The type-switch guard `x.(type)` (Type == nil) is a different construct
// (a type switch, item 6c) and is rejected here. transAssign flips
// CommaOK on the 2-LHS `v, ok := x.(T)` shape (item 6b); a plain
// assertion stays CommaOK false.
func (tr *translator) transTypeAssert(e *ast.TypeAssertExpr) (*ir.TypeAssert, error) {
	if e.Type == nil {
		return nil, fmt.Errorf("translate: `x.(type)` outside a type switch is invalid Go; the type-switch form is a separate construct")
	}
	x, err := tr.transExpr(e.X)
	if err != nil {
		return nil, err
	}
	t, err := tr.transType(e.Type)
	if err != nil {
		return nil, err
	}
	return &ir.TypeAssert{X: x, Type: t}, nil
}

// transTypeSwitch lowers a Go type switch (item 6c):
//
//	switch v := x.(type) { case T: ...; case U: ...; default: ... }
//
// The guard is an *ast.TypeAssertExpr with Type == nil. In go/ast the
// guard lives in TypeSwitchStmt.Assign — an *ast.AssignStmt for the
// binding form (`v := x.(type)`, single identifier LHS) or an
// *ast.ExprStmt for the bare `switch x.(type)` form (Var stays empty).
// A non-nil Init (`switch v := f(); v.(type)`) is rejected: it needs
// *types.Info to type the intermediate. Each case clause must list at
// most one type — `case A, B:` binds the variable at the operand's
// interface type and rides a later item; an empty list is `default`.
func (tr *translator) transTypeSwitch(s *ast.TypeSwitchStmt) (*ir.TypeSwitch, error) {
	if s.Init != nil {
		return nil, fmt.Errorf("translate: type switch with an init statement (`switch v := f(); v.(type)`) not supported yet (item 6c)")
	}
	var guard *ast.TypeAssertExpr
	var varName string
	switch a := s.Assign.(type) {
	case *ast.AssignStmt:
		if a.Tok != token.DEFINE || len(a.Lhs) != 1 || len(a.Rhs) != 1 {
			return nil, fmt.Errorf("translate: type switch assign must be `v := x.(type)`")
		}
		ta, ok := a.Rhs[0].(*ast.TypeAssertExpr)
		if !ok || ta.Type != nil {
			return nil, fmt.Errorf("translate: type switch assign RHS must be a `x.(type)` guard")
		}
		id, ok := a.Lhs[0].(*ast.Ident)
		if !ok {
			return nil, fmt.Errorf("translate: type switch binding LHS must be a plain identifier")
		}
		// `switch _ := x.(type)` discards the binding, exactly like the
		// range-stmt blank: Var stays empty so emit declares nothing.
		if id.Name != "_" {
			varName = id.Name
		}
		guard = ta
	case *ast.ExprStmt:
		ta, ok := a.X.(*ast.TypeAssertExpr)
		if !ok || ta.Type != nil {
			return nil, fmt.Errorf("translate: type switch tag must be `x.(type)`")
		}
		guard = ta
	default:
		return nil, fmt.Errorf("translate: type switch without a `x.(type)` guard (got %T)", s.Assign)
	}
	// The operand must be a plain identifier: emit renders it once per
	// arm (membership test + view conversion), so a side-effecting
	// operand would be evaluated multiple times. Reject loudly now
	// rather than miscompile when call expressions land.
	if _, ok := guard.X.(*ast.Ident); !ok {
		return nil, fmt.Errorf("translate: type switch operand must be a plain identifier (got %T); item 6c", guard.X)
	}
	x, err := tr.transExpr(guard.X)
	if err != nil {
		return nil, err
	}
	ts := &ir.TypeSwitch{X: x, Var: varName}
	seenDefault := false
	for _, stmt := range s.Body.List {
		cc, ok := stmt.(*ast.CaseClause)
		if !ok {
			return nil, fmt.Errorf("translate: type switch body must contain only case clauses (got %T)", stmt)
		}
		tc := &ir.TypeSwitchCase{}
		switch len(cc.List) {
		case 0:
			// default arm: Type stays nil. go/parser accepts duplicate
			// defaults (only the type-checker rejects them), so guard
			// here to keep emit from printing two `else` branches.
			if seenDefault {
				return nil, fmt.Errorf("translate: duplicate `default` arm in type switch")
			}
			seenDefault = true
		case 1:
			if id, ok := cc.List[0].(*ast.Ident); ok && id.Name == "nil" {
				return nil, fmt.Errorf("translate: `case nil:` in a type switch is not supported yet (item 6c)")
			}
			t, err := tr.transType(cc.List[0])
			if err != nil {
				return nil, err
			}
			tc.Type = t
		default:
			return nil, fmt.Errorf("translate: multi-type case `case A, B:` not supported yet (item 6c covers single-type cases and default)")
		}
		body, err := tr.transStmtList(cc.Body)
		if err != nil {
			return nil, err
		}
		tc.Body = body
		ts.Cases = append(ts.Cases, tc)
	}
	return ts, nil
}

func (tr *translator) transCall(c *ast.CallExpr) (*ir.Call, error) {
	fun, err := tr.transExpr(c.Fun)
	if err != nil {
		return nil, err
	}
	args, err := tr.transExprList(c.Args)
	if err != nil {
		return nil, err
	}
	call := &ir.Call{Fun: fun, Args: args, Lit: tr.boundLitCallee(c.Fun)}
	// Method calls (e.g. `conn.Read(buf)`) need result types too, so the
	// emitter can lower `n, err := conn.Read(buf)` as a 2-LHS out-call.
	// Stdlib package calls get the same treatment via stdlibCall.
	if tr.info != nil {
		call.ResultTypes = tr.goTypesToIR(tr.info.TypeOf(c))
	}
	return call, nil
}

// --- expressions ----------------------------------------------------------

func (tr *translator) transExprList(es []ast.Expr) ([]ir.Expr, error) {
	if len(es) == 0 {
		return nil, nil
	}
	out := make([]ir.Expr, 0, len(es))
	for _, e := range es {
		te, err := tr.transExpr(e)
		if err != nil {
			return nil, err
		}
		out = append(out, te)
	}
	return out, nil
}

func (tr *translator) transExpr(e ast.Expr) (ir.Expr, error) {
	if lit := tr.foldConst(e); lit != nil {
		return lit, nil
	}
	switch e := e.(type) {
	case *ast.Ident:
		return tr.transIdent(e), nil
	case *ast.BasicLit:
		return tr.transBasicLit(e)
	case *ast.BinaryExpr:
		return tr.transBinary(e)
	case *ast.UnaryExpr:
		return tr.transUnary(e)
	case *ast.SelectorExpr:
		return tr.transSelector(e)
	case *ast.ParenExpr:
		// Phase 1 IR has no paren node — operator precedence is
		// captured by tree shape, and the emitter can re-paren on
		// output if it needs to. So we transparently unwrap.
		return tr.transExpr(e.X)
	case *ast.CompositeLit:
		return tr.transCompositeLit(e)
	case *ast.IndexExpr:
		return tr.transIndex(e)
	case *ast.SliceExpr:
		return tr.transSlice(e)
	case *ast.TypeAssertExpr:
		return tr.transTypeAssert(e)
	case *ast.FuncLit:
		return tr.transFuncLit(e)
	case *ast.CallExpr:
		// Phase 7: `[]byte(s)` conversion — the Fun is the type
		// expression *ast.ArrayType (byte elem, no length).
		if at, isConv := e.Fun.(*ast.ArrayType); isConv && at.Len == nil {
			if id, isByte := at.Elt.(*ast.Ident); isByte && id.Name == "byte" {
				args, aerr := tr.transExprList(e.Args)
				if aerr != nil {
					return nil, aerr
				}
				return &ir.BuiltinCall{Name: "bytes", Args: args}, nil
			}
		}
		if cv, ok, err := tr.tryNumericConvert(e); err != nil {
			return nil, err
		} else if ok {
			return cv, nil
		}
		// Phase 3 channel-emit sub-item (b): `make (chan T, N)` and
		// `make (chan T)` are intercepted *before* tryBuiltinCall
		// because their first argument is a type expression, not an
		// ordinary Expr. The dedicated `*ir.MakeChan` node carries
		// the element Type and the optional Capacity Expr through to
		// emit's `Channels_Of_<T>.Make (N)` lowering.
		if mc, ok, err := tr.tryMakeChan(e); err != nil {
			return nil, err
		} else if ok {
			return mc, nil
		}
		// Phase 7: `make ([]T, N)` / `make ([]T)` ride a dedicated
		// *ir.MakeSlice node (element Type + optional Len Expr).
		if ms, ok, err := tr.tryMakeSlice(e); err != nil {
			return nil, err
		} else if ok {
			return ms, nil
		}
		// Phase 5 wave 1: a call whose Fun is a stdlib package
		// selector (`strings.Fields(s)`, `os.ReadFile(p)`) is a
		// package call, not a conversion, so it is unambiguous
		// without type info; result types come from *types.Info.
		if sc, ok, err := tr.stdlibCall(e); err != nil {
			return nil, err
		} else if ok {
			return sc, nil
		}
		// Only builtin calls are valid in expression position in
		// Phase 2; general call-as-expression (e.g. `f()` on the RHS
		// of an assign) still needs *types.Info plumbing to
		// distinguish a function call from a type conversion. The
		// builtins return values that the corpus already needs:
		// `xs = append(xs, 4)`, `n := len(xs)`, `if r := recover(); …`.
		b, ok, err := tr.tryBuiltinCall(e)
		if err != nil {
			return nil, err
		}
		if !ok {
			// With *types.Info present a general call's type is
			// known, so method calls (`conn.Read(buf)`) ride
			// transCall — Phase 7 needs their ResultTypes for the
			// 2-LHS out-call lowering. Without info the Phase 2
			// restriction stands.
			if tr.info != nil {
				return tr.transCall(e)
			}
			return nil, fmt.Errorf("translate: general call-as-expression not supported in Phase 2 (only builtin calls and stdlib package calls are)")
		}
		return b, nil
	default:
		return nil, fmt.Errorf("translate: unsupported expr %T", e)
	}
}

// transCompositeLit handles slice, map and named-struct composite
// literals — `[]T{e1, e2}`, `map[K]V{k1: v1, k2: v2}` and
// `Point{X: 1, Y: 2}` — which lower to `*ir.SliceLit`, `*ir.MapLit`
// and `*ir.StructLit` respectively. A named type used as the literal's
// type (`*ast.Ident`) is assumed to name a struct: without *types.Info
// threaded through the translator we cannot yet tell `Point{…}` (struct)
// from `Ints{…}` (a named slice type), and named slice/map types are
// not a supported feature. Fixed-size array literals are post-1.0.
func (tr *translator) transCompositeLit(c *ast.CompositeLit) (ir.Expr, error) {
	if c.Type == nil {
		return nil, fmt.Errorf("translate: composite literal with elided type not supported in Phase 2")
	}
	switch ct := c.Type.(type) {
	case *ast.ArrayType:
		if ct.Len != nil {
			return nil, fmt.Errorf("translate: fixed-size array composite literals not supported in Phase 2")
		}
		elem, err := tr.transType(ct.Elt)
		if err != nil {
			return nil, err
		}
		elems, err := tr.transExprList(c.Elts)
		if err != nil {
			return nil, err
		}
		return &ir.SliceLit{Elem: elem, Elems: elems}, nil
	case *ast.MapType:
		k, err := tr.transType(ct.Key)
		if err != nil {
			return nil, err
		}
		v, err := tr.transType(ct.Value)
		if err != nil {
			return nil, err
		}
		entries, err := tr.transMapEntries(c.Elts)
		if err != nil {
			return nil, err
		}
		return &ir.MapLit{Key: k, Value: v, Entries: entries}, nil
	case *ast.Ident:
		fields, err := tr.transStructFields(c.Elts)
		if err != nil {
			return nil, err
		}
		return &ir.StructLit{TypeName: tr.unaliasTypeName(ct), Fields: fields}, nil
	default:
		return nil, fmt.Errorf("translate: only []T, map[K]V and named-struct composite literals are supported in Phase 4 (got %T)", c.Type)
	}
}

// unaliasTypeName returns the name of the defined type id denotes:
// the identifier itself, unless it names an alias (`type PT = Point`)
// of a defined type, whose name (Point) is what the emitter declared.
func (tr *translator) unaliasTypeName(id *ast.Ident) string {
	if tr.info == nil {
		return id.Name
	}
	tn, ok := tr.info.Uses[id].(*types.TypeName)
	if !ok || !tn.IsAlias() {
		return id.Name
	}
	if n, ok := types.Unalias(tn.Type()).(*types.Named); ok {
		return n.Obj().Name()
	}
	return id.Name
}

// transStructFields lifts a struct composite literal's element list into
// the IR's *StructLitField slice. Go allows two mutually exclusive
// forms: keyed (`Point{X: 1, Y: 2}`, every element a *ast.KeyValueExpr)
// and positional (`Point{1, 2}`, no keys). Mixing them is a Go compile
// error, so we key off the first element and require the rest to match.
// A keyed field's key must be a plain field-name *ast.Ident — the
// parser guarantees that for struct literals, but re-checking here keeps
// a hand-built AST from smuggling a computed key past the IR boundary.
func (tr *translator) transStructFields(elts []ast.Expr) ([]*ir.StructLitField, error) {
	if len(elts) == 0 {
		return nil, nil
	}
	keyed := false
	if _, ok := elts[0].(*ast.KeyValueExpr); ok {
		keyed = true
	}
	fields := make([]*ir.StructLitField, 0, len(elts))
	for _, elt := range elts {
		kv, isKV := elt.(*ast.KeyValueExpr)
		if isKV != keyed {
			return nil, fmt.Errorf("translate: struct literal mixes keyed and positional fields")
		}
		if keyed {
			key, ok := kv.Key.(*ast.Ident)
			if !ok {
				return nil, fmt.Errorf("translate: struct literal field key must be an identifier (got %T)", kv.Key)
			}
			val, err := tr.transExpr(kv.Value)
			if err != nil {
				return nil, err
			}
			fields = append(fields, &ir.StructLitField{Name: key.Name, Value: val})
			continue
		}
		val, err := tr.transExpr(elt)
		if err != nil {
			return nil, err
		}
		fields = append(fields, &ir.StructLitField{Value: val})
	}
	return fields, nil
}

// transMapEntries lifts a Go composite-literal element list into the
// IR's *MapEntry slice. Each element must be a `*ast.KeyValueExpr` —
// Go's grammar guarantees that for `map[K]V{...}` literals, but we
// re-check at the IR boundary so a malformed AST surfaces here
// instead of crashing the emitter.
func (tr *translator) transMapEntries(es []ast.Expr) ([]*ir.MapEntry, error) {
	if len(es) == 0 {
		return nil, nil
	}
	out := make([]*ir.MapEntry, 0, len(es))
	for _, e := range es {
		kv, ok := e.(*ast.KeyValueExpr)
		if !ok {
			return nil, fmt.Errorf("translate: map composite literal entry must be K: V (got %T)", e)
		}
		k, err := tr.transExpr(kv.Key)
		if err != nil {
			return nil, err
		}
		v, err := tr.transExpr(kv.Value)
		if err != nil {
			return nil, err
		}
		out = append(out, &ir.MapEntry{Key: k, Value: v})
	}
	return out, nil
}

func (tr *translator) transIndex(e *ast.IndexExpr) (*ir.IndexExpr, error) {
	x, err := tr.transExpr(e.X)
	if err != nil {
		return nil, err
	}
	idx, err := tr.transExpr(e.Index)
	if err != nil {
		return nil, err
	}
	return &ir.IndexExpr{X: x, Index: idx}, nil
}

// transSlice handles `s[Low:High]`, including the elided forms
// `s[:H]`, `s[L:]`, and `s[:]`. The three-index form `s[L:H:M]` is
// rejected for Phase 2 — capacity-bounded sub-slices are post-1.0.
func (tr *translator) transSlice(e *ast.SliceExpr) (*ir.SliceExpr, error) {
	if e.Slice3 || e.Max != nil {
		return nil, fmt.Errorf("translate: three-index slice expression (s[l:h:m]) not supported in Phase 2")
	}
	x, err := tr.transExpr(e.X)
	if err != nil {
		return nil, err
	}
	var lo, hi ir.Expr
	if e.Low != nil {
		lo, err = tr.transExpr(e.Low)
		if err != nil {
			return nil, err
		}
	}
	if e.High != nil {
		hi, err = tr.transExpr(e.High)
		if err != nil {
			return nil, err
		}
	}
	return &ir.SliceExpr{X: x, Low: lo, High: hi}, nil
}

// transIdent normalises predeclared bool literals (`true`/`false`)
// into ir.Lit with Kind=LitBool. Go represents them as plain Idents
// because they are predeclared identifiers, but the IR — and the
// emitter — treats them as literal values.
func (tr *translator) transIdent(i *ast.Ident) ir.Expr {
	if lit := tr.constLit(i); lit != nil {
		if lit.Kind == ir.LitInt {
			return tr.byteContext(i, lit)
		}
		return lit
	}
	switch i.Name {
	case "true", "false":
		return &ir.Lit{Kind: ir.LitBool, Value: i.Name}
	case "nil":
		return &ir.Lit{Kind: ir.LitNil, Value: "nil"}
	default:
		return &ir.Ident{Name: i.Name}
	}
}

// constLit returns the literal a use of a user-declared constant
// (package-level or local `const`) stands for, or nil when i does not
// denote one. Inlining the value is how constants reach Ada: no
// declaration (and no declaration-order or typing question) is
// emitted, iota is already folded, and the literal is spelled for the
// type the use converts to (an untyped `3` used as a float64 becomes
// 3.0).
func (tr *translator) constLit(i *ast.Ident) *ir.Lit {
	if tr.info == nil {
		return nil
	}
	c, ok := tr.info.Uses[i].(*types.Const)
	if !ok || c.Pkg() == nil {
		// Not a constant, or a universe one (true, false, iota).
		return nil
	}
	tv, ok := tr.info.Types[i]
	if !ok || tv.Value == nil {
		return nil
	}
	return constValueLit(tv.Value, tv.Type)
}

// foldConst returns the literal for a constant *expression* (an
// operator, parenthesised or conversion/builtin-call form: `1 << 40 >>
// 38`, `-5`, `float64(2)`, `len("abc")`) whose value go/types computed
// exactly, spelled for the type the expression has in context. Go
// evaluates constant expressions exactly at compile time, so emitting
// the operations instead would compute them in GADA's (narrower) int at
// run time and could overflow or round where Go does not. Identifiers
// and basic literals keep their own paths (constLit, transBasicLit). A
// constant of a named or sized type (time.Duration, byte, uint8) is left
// to the ordinary lowering, which knows its Ada type; a folded value
// that does not fit its Ada type is a static compile-time error, never
// a silent wrap.
func (tr *translator) foldConst(e ast.Expr) *ir.Lit {
	if tr.info == nil {
		return nil
	}
	lit, isLit := e.(*ast.BasicLit)
	switch e.(type) {
	case *ast.BinaryExpr, *ast.UnaryExpr, *ast.ParenExpr, *ast.CallExpr, *ast.BasicLit:
	default:
		return nil
	}
	tv, ok := tr.info.Types[e]
	if !ok || tv.Value == nil || tv.IsType() {
		return nil
	}
	b, ok := types.Unalias(tv.Type).(*types.Basic)
	if !ok {
		return nil
	}
	if isLit {
		// A literal keeps its own spelling path, except an integer
		// literal Go converts to float (`f += 2`, `f == 5`): Ada has
		// no implicit universal_integer -> Long_Float conversion, so
		// it is spelled `2.0`.
		// (go/types has already converted the value to a float.)
		if b.Info()&types.IsFloat == 0 || lit.Kind != token.INT {
			return nil
		}
	}
	switch b.Kind() {
	case types.Int, types.UntypedInt, types.Float64, types.UntypedFloat,
		types.Bool, types.UntypedBool, types.String, types.UntypedString,
		types.Int8, types.Int16, types.Int32, types.Int64,
		types.Uint, types.Uint16, types.Uint32, types.Uint64,
		types.Uintptr, types.UntypedRune:
		// Typed constants of every Gada.Core.Ints kind fold too: the
		// value is exact and in range for its kind (go/types checked),
		// and the use site's type gives the literal its Ada type.
		return constValueLit(tv.Value, tv.Type)
	}
	return nil
}

// constValueLit spells a constant value as an IR literal of type t
// (nil for a kind the IR cannot carry, e.g. complex).
func constValueLit(v constant.Value, t types.Type) *ir.Lit {
	isFloat := false
	if b, ok := t.Underlying().(*types.Basic); ok {
		isFloat = b.Info()&types.IsFloat != 0
	}
	switch v.Kind() {
	case constant.Bool:
		return &ir.Lit{Kind: ir.LitBool, Value: strconv.FormatBool(constant.BoolVal(v))}
	case constant.String:
		return &ir.Lit{Kind: ir.LitString, Value: strconv.Quote(constant.StringVal(v))}
	case constant.Int:
		if isFloat {
			return &ir.Lit{Kind: ir.LitFloat, Value: v.ExactString() + ".0"}
		}
		return &ir.Lit{Kind: ir.LitInt, Value: v.ExactString(), Type: sizedConstKind(t)}
	case constant.Float:
		f, _ := constant.Float64Val(v)
		return &ir.Lit{Kind: ir.LitFloat, Value: adaFloat(f)}
	}
	return nil
}

// sizedConstKind is the IR kind of a constant typed as one of the
// sized or unsigned integer kinds (nil for int, byte, untyped and
// defined types: their literals take Go int's or the context's type).
func sizedConstKind(t types.Type) ir.Type {
	b, ok := types.Unalias(t).(*types.Basic)
	if !ok {
		return nil
	}
	switch b.Kind() {
	case types.Int8, types.Int16, types.Int32, types.Int64,
		types.Uint, types.Uint16, types.Uint32, types.Uint64,
		types.Uintptr:
		return &ir.IntType{Kind: types.Typ[b.Kind()].Name()}
	}
	return nil
}

// adaFloat formats f as an Ada real literal, which needs a digit on
// both sides of a decimal point ("1.0e+100", never "1e+100").
func adaFloat(f float64) string {
	s := strconv.FormatFloat(f, 'g', -1, 64)
	if strings.ContainsAny(s, ".") {
		return s
	}
	if i := strings.IndexByte(s, 'e'); i >= 0 {
		return s[:i] + ".0" + s[i:]
	}
	return s + ".0"
}

func (tr *translator) transBasicLit(b *ast.BasicLit) (ir.Expr, error) {
	var k ir.LitKind
	switch b.Kind {
	case token.INT:
		k = ir.LitInt
	case token.STRING:
		k = ir.LitString
	case token.FLOAT:
		k = ir.LitFloat
	case token.CHAR:
		return tr.transCharLit(b)
	default:
		return nil, fmt.Errorf("translate: unsupported literal kind %s", b.Kind)
	}
	lit := &ir.Lit{Kind: k, Value: b.Value}
	if k == ir.LitInt {
		return tr.byteContext(b, lit), nil
	}
	return lit, nil
}

// byteContext wraps an integer literal that go/types types as a byte
// (`var b byte = 250`, `b == 10`) in a byte conversion: a byte is an
// Ada Character, so the bare literal would not fit it.
func (tr *translator) byteContext(e ast.Expr, lit *ir.Lit) ir.Expr {
	if _, isByte := tr.typeOf(e).(*ir.ByteType); isByte {
		return &ir.Convert{X: lit, To: &ir.ByteType{}, From: &ir.IntType{}}
	}
	return lit
}

// transCharLit lowers a rune literal ('x', '\n', 'é', '\u00e9') to its
// code point as an integer literal: a rune is an int32 value, and the
// use site's type gives the literal its Ada type. Where go/types says
// the literal is a byte (`r.ReadString('\n')`, `b == 'a'`), it is
// wrapped in a byte conversion, since a byte is an Ada Character.
func (tr *translator) transCharLit(b *ast.BasicLit) (ir.Expr, error) {
	r, _, tail, err := strconv.UnquoteChar(b.Value[1:len(b.Value)-1], '\'')
	if err == nil && tail != "" {
		err = fmt.Errorf("more than one character")
	}
	if err != nil {
		return nil, fmt.Errorf("translate: bad rune literal %s: %w", b.Value, err)
	}
	lit := &ir.Lit{Kind: ir.LitInt, Value: strconv.Itoa(int(r))}
	return tr.byteContext(b, lit), nil
}

func (tr *translator) transBinary(b *ast.BinaryExpr) (*ir.BinOp, error) {
	x, err := tr.transExpr(b.X)
	if err != nil {
		return nil, err
	}
	y, err := tr.transExpr(b.Y)
	if err != nil {
		return nil, err
	}
	if (b.Op == token.EQL || b.Op == token.NEQ) && tr.info != nil {
		// Comparing an `any` with a concrete value converts the value
		// to `any` (Go spec, comparison operators).
		if isEmptyInterface(tr.info.TypeOf(b.X)) {
			y = tr.boxAny(b.Y, y)
		} else if isEmptyInterface(tr.info.TypeOf(b.Y)) {
			x = tr.boxAny(b.X, x)
		}
	}
	op := &ir.BinOp{Op: b.Op.String(), X: x, Y: y, Type: tr.typeOf(b)}
	if b.Op == token.SHL || b.Op == token.SHR {
		op.CountType = tr.typeOf(b.Y)
	}
	return op, nil
}

// transUnary returns *ir.ChanRecv for the channel-receive form
// (`<-c`) and *ir.UnaryOp for everything else. Both implement Expr,
// so widening the return type to the interface keeps the call site
// in transExpr's switch unchanged. The dispatch on token.ARROW lives
// here rather than at transExpr because UnaryExpr is the only AST
// shape Go uses for receive — there is no distinct ast.RecvExpr —
// and centralising the test keeps a future "directional <-chan T
// type" extension on a single seam (it would arrive in transType,
// not here).
func (tr *translator) transUnary(u *ast.UnaryExpr) (ir.Expr, error) {
	x, err := tr.transExpr(u.X)
	if err != nil {
		return nil, err
	}
	if u.Op == token.ARROW {
		// Single-value form. Comma-ok form (`v, ok := <-c`) lands as
		// the same IR shape with CommaOK=true; translate sets the flag
		// at the AssignStmt level (sub-item e), not here, because the
		// receive expression itself does not encode arity — its
		// surrounding LHS does.
		return &ir.ChanRecv{Chan: x, CommaOK: false}, nil
	}
	return &ir.UnaryOp{Op: u.Op.String(), X: x}, nil
}

func (tr *translator) transSelector(sel *ast.SelectorExpr) (*ir.Selector, error) {
	x, err := tr.transExpr(sel.X)
	if err != nil {
		return nil, err
	}
	return &ir.Selector{X: x, Sel: sel.Sel.Name}, nil
}

// tryNumericConvert lowers a Go conversion `T(x)` whose T is an
// integer kind, byte or float64 to *ir.Convert (ADR-0012 decision 4).
// A constant conversion never reaches here: foldConst has already
// folded it to a literal. ok=false for anything else (a call, or a
// conversion to a string, slice or named type).
func (tr *translator) tryNumericConvert(c *ast.CallExpr) (*ir.Convert, bool, error) {
	if tr.info == nil || len(c.Args) != 1 {
		return nil, false, nil
	}
	tv, ok := tr.info.Types[c.Fun]
	if !ok || !tv.IsType() {
		return nil, false, nil
	}
	if _, basic := types.Unalias(tv.Type).(*types.Basic); !basic {
		return nil, false, nil
	}
	to := tr.goOneToIR(tv.Type)
	switch to.(type) {
	case *ir.IntType, *ir.ByteType, *ir.Float64Type:
	case *ir.StringType:
		// string(r) of an integer encodes the rune; string([]byte)
		// stays the "string" builtin.
		switch tr.typeOf(c.Args[0]).(type) {
		case *ir.IntType, *ir.ByteType:
		default:
			return nil, false, nil
		}
	default:
		return nil, false, nil
	}
	x, err := tr.transExpr(c.Args[0])
	if err != nil {
		return nil, false, err
	}
	return &ir.Convert{X: x, To: to, From: tr.typeOf(c.Args[0])}, true, nil
}
