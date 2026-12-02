// Package emit produces Ada source from GADA IR.
//
// Phase 1 scope mirrors the corpus in
// compiler/internal/translate/testdata: package-level functions made
// of assignments, ifs, classic-or-infinite for-loops, returns, and
// calls; expressions over the four basic types int / string / bool /
// float64; and a single recognised standard-library call,
// `fmt.Println`. Anything outside that subset returns an explicit
// "not supported in Phase 1" error rather than producing silently
// wrong Ada.
//
// Output shape, one Ada compilation unit per ir.File:
//
//   - Go `package main` becomes a standalone subprogram, `procedure
//     Main is ... end Main;`. If the file contains a `func main()`
//     (no params, no results), its body forms the procedure body and
//     any other top-level functions become nested subprograms.
//     Otherwise the procedure body is `null;` and every Go func is
//     nested.
//   - Any other package becomes an Ada package body, `package body P
//     is ... end P;`, with each top-level Go func emitted as a
//     sibling subprogram.
//
// Type mapping: int→Gada.Core.Ints.Int (ADR-0012), string→String, bool→Boolean,
// float64→Long_Float.
//
// `:=` assignments at the head of a function body are hoisted into
// the declarative region; subsequent plain `=` becomes Ada `:=`. The
// trivial integer for-loop pattern
// `for i := S; i < E; i = i + 1 { ... }` is recognised and emitted as
// `for I in S .. E - 1 loop ... end loop;`. The bare `for { ... }`
// becomes Ada `loop ... end loop;`.
//
// `fmt.Println(...)` is rewritten to `Println (...)` and a top-of-
// file `with Gada.Core.IO; use Gada.Core.IO;` is added when the file
// imports "fmt".
//
// Identifier policy: Go names are first-letter-capitalised so they
// look canonically Ada. A name whose lowercase form is an Ada reserved
// word (e.g. Go `loop`) gains a `_K` suffix to avoid the collision.
package emit

import (
	_ "embed"
	"fmt"
	"io"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/gada-lang/gada/compiler/internal/ir"
)

// ProjectTemplate is the text/template body of the GNAT project file
// the `gada build` driver renders alongside emitted Ada sources. It
// is exposed as a string so the driver in compiler/cmd/gada can fill
// it without depending on an on-disk path. The fields are:
//
//	{{.ProjectName}}    Ada project name (also the .gpr base name)
//	{{.RuntimeProject}} Path (without extension) to gada_core.gpr
//	{{.SourceDir}}      Directory holding emitted .adb / .ads files
//	{{.ObjectDir}}      gprbuild's object directory
//	{{.ExecDir}}        Where the produced binary lands
//	{{.MainFile}}       Main subprogram's source file (e.g. "main.adb")
//
//go:embed template.gpr.tmpl
var ProjectTemplate string

// Package writes the Ada compilation unit for the given IR package
// to w. Phase 1 expects the package to contain exactly one file; the
// translator currently produces one *ir.File per Go source file, so
// this contract holds end-to-end.
func Package(p *ir.Package, w io.Writer) error {
	files, err := PackageFiles(p)
	if err != nil {
		return err
	}
	_, err = io.WriteString(w, files["main.adb"])
	return err
}

// PackageFiles emits every compilation unit for p, keyed by file name.
// The main unit is always "main.adb" (what the project template's
// `for Main use` points at); a `package main` file declaring interface
// types additionally yields "main_types.ads" / "main_types.adb", because
// Ada only permits abstract/dispatching subprograms in a package
// spec/body — never nested inside `procedure Main`.
func PackageFiles(p *ir.Package) (map[string]string, error) {
	if p == nil {
		return nil, fmt.Errorf("emit: nil package")
	}
	if len(p.Files) != 1 {
		return nil, fmt.Errorf("emit: expected exactly one file, got %d", len(p.Files))
	}
	e := newEmitter(p.Name, p.Files[0])
	if err := e.run(); err != nil {
		return nil, err
	}
	files := map[string]string{"main.adb": e.buf.String()}
	for name, content := range e.aux {
		files[name] = content
	}
	return files, nil
}

// emitter accumulates Ada source into buf with a current indent
// level. Errors are sticky on err and silence further work via the
// guards in emitStmt / emitExpr / etc.
//
// Phase 2 added these cross-cutting maps:
//
//   - sliceElems[k]  = first ir.Type seen with Ada base name k
//     (e.g. "Integer" → *ir.IntType{}). Drives the
//     `package Slices_Of_<T> is new …` instantiation
//     list emitted at the top of the decl region;
//     one entry per distinct element type per file.
//   - sliceElemOrder = insertion-ordered list of element-type keys,
//     so the emitted Ada is deterministic regardless
//     of map iteration order.
//   - mapPairs[k]    = first *ir.MapType seen with canonical pair key
//     k = "<KAdaName>_To_<VAdaName>". Drives the
//     `package Maps_Of_<K>_To_<V> is new …` block
//     emitted alongside the slice instantiations.
//   - mapPairOrder   = insertion-ordered list of pair keys (stable
//     output regardless of Go map iteration).
//   - localTypes     = subprogram-local name → declared type. Built
//     from the active function's params and from
//     Define-true `:=` assigns at the head of its
//     body. Read by IndexExpr / SliceExpr / the
//     slice-typed BuiltinCalls (append/len/cap) and
//     by the map-side IndexExpr / range / delete /
//     len so they can pick the right
//     Slices_Of_<T> or Maps_Of_<K>_To_<V> for
//     dispatch.
type emitter struct {
	pkgName string
	file    *ir.File

	buf    *strings.Builder
	aux    map[string]string // extra compilation units (main_types.ads/.adb) for interface-bearing package main; main.adb always lands in buf
	indent int

	needsCoreIO         bool
	needsCoreDefer      bool            // any DeferStmt seen → emit `with Gada.Core.Defer;`
	needsCoreUTF8       bool            // a range over a string → emit `with Gada.Core.UTF8;`
	needsCorePanic      bool            // any panic/recover BuiltinCall seen → emit `with Gada.Core.Panic;`, `with Gada.Std.Any_Values;` and `package Panic_Of_Any is new ...`
	curRecoverToken     bool            // the subprogram being emitted took Go's recover token (anyval.go)
	curPanicFrame       bool            // the subprogram being emitted follows the panic frame protocol (anyval.go)
	recoverFuncs        map[string]bool // file functions that call recover() directly
	recoverMethods      map[string]bool // file method names whose body calls recover() directly
	emptySelect         bool            // a `select {}` (Scheduler.Block_Forever) is seen: main opts in to deadlock detection
	needsAsyncScheduler bool            // any GoStmt seen → emit `with Gada.Async.Scheduler;` and the per-subprogram closure-and-Unused_G scaffolding
	needsGoArgs         bool            // any `go f(args)` with a non-empty arg list → emit `with Ada.Unchecked_Conversion;` / `with Ada.Unchecked_Deallocation;` / `with System;` for the per-spawn Go_Closure_<n> record + Allocate_Closure_<n> + Go_Worker_<n> scaffolding
	needsReflect        bool            // any `type` declaration → emit `with Gada.Reflect.Types; with Gada.Reflect.Registry;` and the module-init Register_Type sequence (Phase 4 item 2c)
	needsIfaceReg       bool            // any proven (concrete, interface) satisfaction pair → emit `with Gada.Reflect.Interfaces;` and the module-init Register calls (Phase 4 item 4c-ii)
	sliceElems          map[string]ir.Type
	sliceElemOrder      []string
	mapPairs            map[string]*ir.MapType
	mapPairOrder        []string
	chanElems           map[string]ir.Type // mirror of sliceElems but for `chan T` — drives one `package Channels_Of_<T> is new Gada.Async.Channels.Bounded (Element_Type => T);` per distinct chan element-type per file. Keyed by Ada base name (e.g. "Integer"). Inserted by recordChanElem; insertion order preserved in chanElemOrder.
	chanElemOrder       []string

	// chanIdentTypes maps a file-wide Ident name → the chan element
	// type it refers to. Populated by the pre-scan from every chan-
	// typed function parameter and every `c := make(chan T, …)`
	// head-of-body local. SelectStmt's chan operand is always an
	// Ident in v1, so this lookup is sufficient to derive the
	// element type a select needs without per-subprogram
	// localTypes plumbing (which only arrives during emitSubprogram
	// and isn't available during the file pre-walk).
	chanIdentTypes map[string]ir.Type

	// selectorElems is the subset of chan element types that any
	// select statement in the file actually references. Drives the
	// `Selectors_Of_<T>` instantiation list emitted alongside
	// Channels_Of_<T>. Subset-of (not equal-to) chanElems because a
	// chan type used only outside select doesn't need a Selector.
	selectorElems        map[string]ir.Type
	selectorElemOrder    []string
	localTypes           map[string]ir.Type
	globals              []*ir.VarDecl      // package-level vars, in source order
	globalTypes          map[string]ir.Type // package-level var name → type; seeds localTypes per subprogram
	globalUnbounded      map[string]bool    // package-level string vars (Unbounded_String); seeds unboundedStrings
	globalInits          []*ir.VarDecl      // package-level vars whose initialiser calls a function: assigned at program start
	rangeCounter         int
	loopCounter          int                     // file-wide numbering of emitted Go loops (Loop_N / Continue_N)
	loopStack            []*loopFrame            // enclosing Go loops (nil: a select or type switch) for break/continue
	selectCounter        int                     // file-wide 1..N numbering for each emitted select site; suffixes Gada_Sel_Cases_<n> / Gada_Sel_Idx_<n> / Gada_V_<n>_<i> / Gada_OK_<n>_<i> to keep nested selects from shadowing each other's locals (Ada would shadow legally, but unique names keep gprbuild diagnostics actionable).
	goIndex              map[*ir.GoStmt]int      // file-wide 1..N numbering of every GoStmt; populated once before any subprogram emits and consulted by both `emitGoEntryDecls` (entry-point names) and `emitStmt`'s GoStmt arm (Spawn target). Storing the index on the AST-node identity rather than on a per-subprogram counter is the only design that survives future function literals — a nested anonymous closure that itself contains go-stmts cannot corrupt an enclosing subprogram's numbering because each *ir.GoStmt pointer carries its own pre-assigned index.
	funcByName           map[string]*ir.Function // file-wide name → top-level Function decl, so a `go f(x, y)` site can resolve f's parameter names + declared types to build the matching Go_Closure_<n> record and unpack it into correctly-named locals. Populated alongside collectSliceElems.
	structByName         map[string]*ir.StructType
	localTypeNames       map[string]bool              // file-wide type name → its struct definition, so emitStructLit can consult the declared field set: an Ada record aggregate must supply a value for every component (RM 4.3.1), so a literal that omits fields, names a non-struct type, or has a single positional field needs the declared fields to lower correctly (or to be rejected loudly). Populated alongside funcByName.
	interfaceNames       map[string]bool              // file-wide set of interface type names, so typeName renders a NamedType referring to an interface as the class-wide `Name'Class` view (which dispatches) rather than a plain type name. Populated alongside structByName.
	dispatchMethodNames  map[string]bool              // file-wide set of interface method names — the only methods with an emitted subprogram (5b-i abstract op + 5c overriding body) and hence the only callable ones. A method-call selector whose name is absent would emit a dangling `X.M`, so emitCallStmt rejects it. Populated alongside interfaceNames.
	emptyInterfaceNames  map[string]bool              // file-wide set of method-less interface names (Go's `any`, or a named `interface{}`). No concrete type derives an empty interface (5b), so a type assertion `x.(T)` whose operand is one has no legal Ada view conversion; emitTypeAssert rejects it. Populated alongside interfaceNames.
	needsHandlerAccess   bool                         // a http.HandleFunc(p, fn) call takes fn'Address as a library-level access value, so package main must use the three-unit Main_Types layout (siblings at library level), not nest them in procedure Main
	needsHTTPServerStop  bool                         // a http.ListenAndServe call is live at exit; emit Gada.Std.Http.Stop_Server before Scheduler.Shutdown so the blocked accept loop can finish and Drain cannot hang
	stdlibImports        map[string]string            // Go local import name → Ada package (e.g. "strings" → "Gada.Std.Strings"), from StdlibPackages. Drives the `with Gada.Std.*;` clauses and the qualified-call lowering of `strings.ToUpper(x)` → `Gada.Std.Strings.To_Upper (X)`.
	needsUnbounded       bool                         // a []string ([]string → String_Vectors of Unbounded_String) is used → `with Ada.Strings.Unbounded;`
	needsStdErrors       bool                         // an error-typed value (e.g. os.ReadFile's err) is used → `with Gada.Std.Errors;`
	needsStdBytes        bool                         // a []byte value (os.ReadFile result, string([]byte)) is used → `with Gada.Std.Bytes;`
	needsStdStrings      bool                         // len(os.Args) lowers through Gada.Std.Strings.String_Vectors
	needsTimeDurationOps bool                         // Duration arithmetic/unit constant used → `use type Gada.Std.Time.Duration;`
	pendingHead          []pendingHeadInit            // per-subprogram queue of head-of-body defines whose *initialisation* must run at the top of the body in source order (2-LHS stdlib out-calls, and any := whose RHS references an out-call result — Go evaluates RHS at the := point, but Ada declarative initialisers run before the body, so these are declared bare and initialised in the body). Drained by emitPendingHead at body top. Reset per subprogram.
	deferredDecls        map[string]bool              // names whose decl initialiser was deferred to the body (out-call targets and anything referencing them).
	unboundedStrings     map[string]bool              // local string vars, declared as Unbounded_String (Ada String objects are bound-constrained; Go strings are variable-length).
	discardSeq           int                          // numbering for the Discard_N locals that stand in for `_` in stdlib out-call positions (unique per file)
	curFn                *ir.Function                 // the subprogram being emitted (results drive `return` lowering, multi.go)
	deferSites           map[*ir.DeferStmt]*deferSite // hoisted defer sites, armed by their defer statement (defer.go)
	forwards             map[*ir.Call][]string        // hoisted multi-value calls forwarded as an argument list (`g(f())`) -> the Go names of the temps holding their results (multi.go)
	inMainExitLoop       bool                         // emitting main\'s body inside the Go_Main_Body loop: a bare `return` lowers to `exit Go_Main_Body;` so Exit_Main still runs (ADR-0011)
	jsonStructOrder      []string                     // Phase 7 item 2b: struct types needing generated Json_Marshal_T/Json_Unmarshal_T, in discovery order
	jsonStructSeen       map[string]bool              // dedup set for jsonStructOrder
	pendingRecvs         []pendingChanRecv            // per-subprogram queue of `v := <-c` defines whose body-side `Channels_Of_T.Receive (C, V, Discard_OK)` block has not yet been emitted. Filled by emitVarDecl, drained at the top of the body by emitSubprogram in source order so the receive happens before any subsequent body statement (matching Go's "RHS evaluates at the := point" semantics). Reset at every emitSubprogram call.
	pendingAsserts       []pendingTypeAssert          // per-subprogram queue of `v, ok := x.(T)` (comma-ok, item 6b) defines whose body-side membership-test + guarded-conversion block has not yet been emitted. Filled by emitVarDecl, drained at the top of the body by emitSubprogram in source order (same "RHS evaluates at the := point" rule). Reset at every emitSubprogram call.
	litFuncs             map[*ir.FuncLit]*ir.Function // the nested subprogram of each function literal (closure.go)
	litDeclared          map[*ir.FuncLit]bool         // literals whose subprogram is declared (closure.go)
	outerLocals          map[string]ir.Type           // the enclosing function's variable types, for the literal being emitted (closure.go)
	outerUnbounded       map[string]bool              // ... and its Unbounded_String variables
	headNames            map[string]bool              // Go names the current subprogram declares in its declarative region (a deferred call can see only these)
	bodyExit             string                       // non-empty: the loop label a `return` leaves so a single named result is read after the deferred calls ran
	resultAlias          map[string]string            // named result -> its reserved alias, for results an inner declaration hides (resultalias.go)
	err                  error

	// Goroutine entry points are hoisted out of the spawning frame
	// (emitGoEntryDecls); these place each go statement's scaffolding.
	goOrder []*ir.GoStmt                // every GoStmt in goIndex order, for emitting the hoisted spawn scaffolding (emitGoEntryDecls / emitGoEntryBodies)
	goOwner map[*ir.GoStmt]*ir.Function // the top-level function (or method) whose body, or a function literal inside it, holds the GoStmt; selects the compilation unit whose outermost declarative region gets its scaffolding
	walkFn  *ir.Function                // the top-level function the pre-walk is in (goOwner's source)
}

// pendingChanRecv pairs a `v := <-c` (sub-item d) or `v, ok := <-c`
// (sub-item e) LHS name(s) with their chan operand and pre-resolved
// Channels_Of_<T> instantiation prefix. OKName empty = single-value
// form (sub-item d): emit wraps Receive in an inner declare scope
// with a local Discard_OK Boolean. OKName non-empty = comma-ok form
// (sub-item e): OK is declared in the function's outer declarative
// region (visible to the rest of the body) and Receive emits as a
// single statement at body level — no inner scope, because the OK
// flag IS the user's `ok` variable.
// pendingOutCall pairs a 2-LHS stdlib out-call define
// (`data, err := os.ReadFile(p)`) with its declared LHS names; the
// body-side `Gada.Std.OS.Read_File (P, Data, Err);` statement is
// emitted when the queue drains at the top of the subprogram body.
type pendingOutCall struct {
	call *ir.Call
	lhs  []string
	post []string // `X := Temp;` copies run after the call (aliasing targets)
}

// pendingHeadInit is one head-of-body define whose initialisation is
// deferred to the body (outCall != nil) or a plain `v := rhs` whose
// RHS references a deferred name (outCall == nil).
type pendingHeadInit struct {
	outCall *pendingOutCall
	lhs     string
	name    string // Go spelling of lhs, for unboundedStrings lookups
	rhs     ir.Expr
}

type pendingChanRecv struct {
	LHSName string
	OKName  string
	Chan    ir.Expr
	Pkg     string
}

// pendingTypeAssert pairs a `v, ok := x.(T)` (CommaOK, item 6b) LHS
// name with its operand and the pre-validated Ada struct type name of
// the asserted target. The declarative region has already emitted
// `V : T := <zero>; OK : Boolean;`; emitTypeAssertBlock drains the
// body-side `OK := X in T'Class; if OK then V := T (X); end if;` at
// the top of the subprogram body, in source order.
type pendingTypeAssert struct {
	LHSName string
	OKName  string
	X       ir.Expr
	Target  string
	any     *anyTarget // non-nil: the operand is an `any` (anyval.go)
}

func newEmitter(pkg string, f *ir.File) *emitter {
	e := &emitter{
		pkgName:             pkg,
		file:                f,
		buf:                 &strings.Builder{},
		aux:                 map[string]string{},
		sliceElems:          map[string]ir.Type{},
		mapPairs:            map[string]*ir.MapType{},
		chanElems:           map[string]ir.Type{},
		chanIdentTypes:      map[string]ir.Type{},
		selectorElems:       map[string]ir.Type{},
		goIndex:             map[*ir.GoStmt]int{},
		goOwner:             map[*ir.GoStmt]*ir.Function{},
		funcByName:          map[string]*ir.Function{},
		forwards:            map[*ir.Call][]string{},
		structByName:        map[string]*ir.StructType{},
		localTypeNames:      map[string]bool{},
		interfaceNames:      map[string]bool{},
		dispatchMethodNames: map[string]bool{},
		emptyInterfaceNames: map[string]bool{},
		stdlibImports:       map[string]string{},
		deferredDecls:       map[string]bool{},
		unboundedStrings:    map[string]bool{},
		globalTypes:         map[string]ir.Type{},
		globalUnbounded:     map[string]bool{},
		jsonStructOrder:     []string{},
		jsonStructSeen:      map[string]bool{},
	}
	for _, imp := range f.Imports {
		local := ir.ImportLocalName(imp, f.Aliases[imp])
		if local == "." {
			e.err = fmt.Errorf("emit: dot import of %q is not supported (qualified stdlib calls only)", imp)
			return e
		}
		if imp == "fmt" {
			if local != "fmt" {
				// The fmt special case (isFmtPrintln) matches the
				// literal `fmt` prefix; a renamed fmt would silently
				// fall through to the method-call path.
				e.err = fmt.Errorf("emit: renamed import of \"fmt\" (as %q) is not supported yet", local)
				return e
			}
			// `fmt` keeps its Phase 1 special case (Gada.Core.IO.Print
			// family) until Gada.Std.Fmt lands and supersedes it.
			e.needsCoreIO = true
			continue
		}
		ada, ok := ir.StdlibPackages[imp]
		if !ok {
			e.err = fmt.Errorf("emit: unsupported import %q (Phase 5 stdlib wave 1: %s)", imp, strings.Join(ir.StdlibWave1, ", "))
			return e
		}
		// Keyed by the import's local name — the alias when renamed —
		// exactly as the translator bound it.
		e.stdlibImports[local] = ada
		// Side with-clauses the ports need: strings pulls in
		// Ada.Strings.Unbounded ([]string → String_Vectors of
		// Unbounded_String, with To_String/To_Unbounded_String at
		// the element boundary), os/errors pull in Gada.Std.Errors
		// for the Error_Access error values.
		if imp == "strings" {
			e.needsUnbounded = true
		}
		if imp == "os" || imp == "errors" || imp == "net" ||
			imp == "encoding/json" || imp == "net/http" ||
			imp == "crypto/aes" || imp == "crypto/cipher" {
			e.needsStdErrors = true
		}
		if imp == "os" || imp == "bytes" || imp == "net" ||
			imp == "encoding/json" || imp == "net/http" {
			e.needsStdBytes = true
		}
	}
	e.collectSliceElems()
	return e
}

// goNameToAdaMember converts an exported Go identifier to the Ada
// member name the Gada.Std ports use: CamelCase splits at each
// lower→upper boundary ("ToUpper" → "To_Upper", "ReadAll" →
// "Read_All"), while all-caps initialisms stay together ("EOF" →
// "EOF", "Atoi" → "Atoi"). The first rune is capitalised to match the
// runtime's Ada style, and a name that would collide with an Ada
// reserved word gets the `_K` suffix (same rule as adaIdent).
func goNameToAdaMember(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	var b strings.Builder
	for i, c := range r {
		if i > 0 && unicode.IsUpper(c) {
			prev := r[i-1]
			if unicode.IsLower(prev) ||
				(unicode.IsUpper(prev) && i+1 < len(r) && unicode.IsLower(r[i+1])) {
				b.WriteByte('_')
			}
		}
		if i == 0 {
			c = unicode.ToUpper(c)
		}
		b.WriteRune(c)
	}
	out := b.String()
	if isAdaReserved(out) {
		return out + "_K"
	}
	return out
}

// collectSliceElems walks the file's IR to surface every element type
// that appears under any *ir.SliceType (in params/results) or
// *ir.SliceLit (in expressions). It runs once at construction time so
// the with-clause and instantiation block can be emitted before any
// subprogram body. Slice-of-slice (`[][]T`) recurses through Elem
// naturally; the leaf record is keyed by its Ada base name.
func (e *emitter) collectSliceElems() {
	// A proven (concrete, interface) satisfaction pair means the module
	// init also registers satisfaction (Phase 4 item 4c-ii). Computed
	// here so run() can emit the with-clause before the body.
	e.needsIfaceReg = len(satisfiedPairs(e.file.Decls)) > 0
	for _, d := range e.file.Decls {
		if vd, ok := d.(*ir.VarDecl); ok {
			e.collectGlobal(vd)
			continue
		}
		if td, ok := d.(*ir.TypeDecl); ok {
			e.localTypeNames[td.Name] = true
			// A defined type means the file carries reflect metadata to
			// register at module init (Phase 4 item 2c).
			e.needsReflect = true
			// Index struct types by name so emitStructLit can check a
			// composite literal against the declared field set, and
			// interface names so typeName renders a NamedType referring
			// to one as `Name'Class`.
			switch u := td.Underlying.(type) {
			case *ir.StructType:
				e.structByName[td.Name] = u
			case *ir.InterfaceType:
				e.interfaceNames[td.Name] = true
				if len(u.Methods) == 0 {
					e.emptyInterfaceNames[td.Name] = true
				}
				for _, m := range u.Methods {
					e.dispatchMethodNames[m.Name] = true
				}
			}
			continue
		}
		fn, ok := d.(*ir.Function)
		if !ok {
			continue
		}
		// Index every top-level function by name so a `go f(args)` site
		// can recover f's parameter names + types to shape the per-spawn
		// closure record (see emitGoClosureWithArgs).
		// A method never displaces a plain function of the same name
		// (Go allows both; only the function is callable by name).
		if prev := e.funcByName[fn.Name]; prev == nil || prev.Receiver != nil {
			e.funcByName[fn.Name] = fn
		}
		for _, p := range fn.Params {
			e.recordTypeInTree(p.Type)
			// Chan-typed parameters become file-wide chanIdentTypes
			// entries so SelectStmt can resolve its operand's element
			// type during walkStmt — that pre-walk runs before
			// localTypes is populated for any subprogram.
			if ct, ok := p.Type.(*ir.ChanType); ok && p.Name != "" {
				e.chanIdentTypes[p.Name] = ct.Elem
			}
		}
		for _, p := range fn.Results {
			e.recordTypeInTree(p.Type)
		}
		// Same lift for `c := make(chan T, …)` head-of-body locals.
		// Falls back silently if the leading `:=` isn't a chan-make
		// shape; any non-chan local doesn't pollute the map.
		for _, s := range fn.Body {
			a, ok := s.(*ir.Assign)
			if !ok || !a.Define {
				break
			}
			if len(a.LHS) != 1 || len(a.RHS) != 1 {
				continue
			}
			id, ok := a.LHS[0].(*ir.Ident)
			if !ok {
				continue
			}
			if mc, ok := a.RHS[0].(*ir.MakeChan); ok {
				e.chanIdentTypes[id.Name] = mc.Elem
			}
		}
		e.walkFn = fn
		e.walkStmts(fn.Body)
		e.walkFn = nil
	}
	// A runtime error in a goroutine is a Go panic: while its deferred
	// calls run, main must not end the program first (one of them may
	// be what wakes main, `defer wg.Done()`), and the report must come
	// from the goroutine. Only a panic instance's frames count a
	// goroutine as unwinding a panic (Gada.Core.Process.Panic_Begins),
	// so a program with goroutines and deferred calls carries one even
	// when it never says panic or recover.
	if e.pkgName == "main" && e.needsAsyncScheduler && e.needsCoreDefer {
		e.needsCorePanic = true
	}
}

// collectGlobal registers a package-level var: its type (for every
// subprogram's localTypes), the instantiations and with-clauses its
// type and initialiser need, and whether its initialiser must run at
// program start (it calls a function, which Ada cannot elaborate
// before the function body, or reads a var that is itself assigned at
// program start).
func (e *emitter) collectGlobal(vd *ir.VarDecl) {
	e.globals = append(e.globals, vd)
	e.globalTypes[vd.Name] = vd.Type
	e.recordTypeInTree(vd.Type)
	e.noteErrorType(vd.Type)
	if _, isStr := vd.Type.(*ir.StringType); isStr {
		e.globalUnbounded[vd.Name] = true
		e.needsUnbounded = true
	}
	if ct, ok := vd.Type.(*ir.ChanType); ok {
		e.chanIdentTypes[vd.Name] = ct.Elem
	}
	if vd.Value != nil {
		e.walkExpr(vd.Value)
		// Deferred too: an initialiser reading a deferred var, which
		// still holds its zero value while Ada elaborates this one.
		if exprAny(vd.Value, func(x ir.Expr) bool {
			if _, isCall := x.(*ir.Call); isCall {
				return true
			}
			id, isIdent := x.(*ir.Ident)
			return isIdent && e.isDeferredGlobal(id.Name)
		}) {
			e.globalInits = append(e.globalInits, vd)
		}
	}
}

// isDeferredGlobal reports whether the package var name is assigned at
// program start rather than at its declaration.
func (e *emitter) isDeferredGlobal(name string) bool {
	for _, vd := range e.globalInits {
		if vd.Name == name {
			return true
		}
	}
	return false
}

// isDeferredInit reports whether vd's initialiser runs at program start.
func (e *emitter) isDeferredInit(vd *ir.VarDecl) bool {
	for _, d := range e.globalInits {
		if d == vd {
			return true
		}
	}
	return false
}

// exprAny reports whether pred holds for x or any sub-expression of it.
func exprAny(x ir.Expr, pred func(ir.Expr) bool) bool {
	if x == nil {
		return false
	}
	if pred(x) {
		return true
	}
	sub := func(xs ...ir.Expr) bool {
		for _, s := range xs {
			if exprAny(s, pred) {
				return true
			}
		}
		return false
	}
	switch x := x.(type) {
	case *ir.Call:
		return sub(x.Fun) || sub(x.Args...)
	case *ir.BinOp:
		return sub(x.X, x.Y)
	case *ir.UnaryOp:
		return sub(x.X)
	case *ir.Convert:
		return sub(x.X)
	case *ir.Selector:
		return sub(x.X)
	case *ir.IndexExpr:
		return sub(x.X, x.Index)
	case *ir.SliceExpr:
		return sub(x.X, x.Low, x.High)
	case *ir.SliceLit:
		return sub(x.Elems...)
	case *ir.MapLit:
		for _, en := range x.Entries {
			if sub(en.Key, en.Value) {
				return true
			}
		}
	case *ir.StructLit:
		for _, f := range x.Fields {
			if sub(f.Value) {
				return true
			}
		}
	case *ir.BuiltinCall:
		return sub(x.Args...)
	case *ir.TypeAssert:
		return sub(x.X)
	case *ir.ChanRecv:
		return sub(x.Chan)
	case *ir.MakeSlice:
		return sub(x.Len)
	case *ir.MakeChan:
		return sub(x.Capacity)
	}
	return false
}

// emitGlobalVars declares the package-level vars at the current
// indent, in source order, through the same path as a local `:=` /
// `var` (so strings become Unbounded_String, vectors get their empty
// initialiser, …). A var whose initialiser calls a function is
// declared with its zero value here and assigned by emitGlobalInits.
func (e *emitter) emitGlobalVars() {
	for n := range e.globalUnbounded {
		e.unboundedStrings[n] = true
	}
	for _, vd := range e.globals {
		var rhs ir.Expr = &ir.ZeroVal{Type: vd.Type}
		if vd.Value != nil && !e.isDeferredInit(vd) {
			rhs = vd.Value
		}
		e.emitVarDecl(&ir.Assign{
			LHS:    []ir.Expr{&ir.Ident{Name: vd.Name}},
			Define: true,
			RHS:    []ir.Expr{rhs},
			Types:  []ir.Type{vd.Type},
		})
	}
}

// emitGlobalInits runs package initialisation at the start of the
// program, as Go does before main: the call-initialised package-level
// vars are assigned in initialisation order (the translator puts the
// VarDecls in types.Info.InitOrder), then every `func init()` is
// called in source order.
func (e *emitter) emitGlobalInits() bool {
	for _, vd := range e.globalInits {
		e.emitAssign(&ir.Assign{
			LHS: []ir.Expr{&ir.Ident{Name: vd.Name}},
			RHS: []ir.Expr{vd.Value},
		})
	}
	inits := e.initFuncs()
	for _, fn := range inits {
		e.println(adaIdent(fn.Name) + ";")
	}
	return len(e.globalInits) > 0 || len(inits) > 0
}

// initFuncs returns the file's `func init()` declarations in source
// order.
func (e *emitter) initFuncs() []*ir.Function {
	var out []*ir.Function
	for _, d := range e.file.Decls {
		if fn, ok := d.(*ir.Function); ok && fn.IsInitFunc() {
			out = append(out, fn)
		}
	}
	return out
}

// recordSelectorElem mirrors recordChanElem but for selects. Called
// from walkStmt's SelectStmt arm for each Send / Recv case so the
// emitted Selectors_Of_<T> instantiation list is the minimal set
// the file's selects actually reference — not every chan type in
// the file (a "with Gada.Async.Selector;" + unused instantiation
// surface would trigger -gnatwa noise and obscure the runtime spec
// alignment).
func (e *emitter) recordSelectorElem(elem ir.Type) {
	if elem == nil {
		return
	}
	name, err := elemBaseName(elem)
	if err != nil {
		return
	}
	if _, present := e.selectorElems[name]; !present {
		e.selectorElems[name] = elem
		e.selectorElemOrder = append(e.selectorElemOrder, name)
	}
}

func (e *emitter) recordTypeInTree(t ir.Type) {
	if t == nil {
		return
	}
	switch t := t.(type) {
	case *ir.SliceType:
		e.recordSliceElem(t.Elem)
		e.recordTypeInTree(t.Elem)
	case *ir.MapType:
		e.recordMapPair(t)
		e.recordTypeInTree(t.Key)
		e.recordTypeInTree(t.Value)
	case *ir.ChanType:
		e.recordChanElem(t.Elem)
		e.recordTypeInTree(t.Elem)
	}
}

// recordMapPair adds m to mapPairs/mapPairOrder if its (K, V) shape
// is fresh. The canonical key is "<KName>_To_<VName>", computed from
// elemBaseName so unsupported key/value types fail fast at the
// pre-scan rather than deep inside per-call dispatch.
func (e *emitter) recordMapPair(m *ir.MapType) {
	key, err := mapPairKey(m)
	if err != nil {
		e.fail(err)
		return
	}
	if _, present := e.mapPairs[key]; !present {
		e.mapPairs[key] = m
		e.mapPairOrder = append(e.mapPairOrder, key)
	}
}

// recordChanElem mirrors recordSliceElem for chans. The elemBaseName
// computation is shared because Channels_Of_<T> follows the exact
// same naming discipline as Slices_Of_<T> — Ada Identifier-friendly
// base names so the emitted instantiation list compiles without
// further mangling.
func (e *emitter) recordChanElem(elem ir.Type) {
	if nt, ok := elem.(*ir.NamedType); ok && nt.Name == "Time" {
		if _, imported := e.stdlibImports["time"]; imported {
			if !e.localTypeNames["Time"] {
				return // rides Gada.Std.Time.Time_Channels
			}
		}
	}
	name, err := elemBaseName(elem)
	if err != nil {
		e.fail(err)
		return
	}
	if _, present := e.chanElems[name]; !present {
		e.chanElems[name] = elem
		e.chanElemOrder = append(e.chanElemOrder, name)
	}
}

func (e *emitter) recordSliceElem(elem ir.Type) {
	// []string / []byte do not get a Slices_Of_* instantiation: their
	// element types are uncontrolled/controlled, so they map to the
	// Gada.Std.Strings.String_Vectors / Gada.Std.Bytes.Byte_Vectors
	// packages instead (see slicePkgFor).
	if _, ok := elem.(*ir.StringType); ok {
		return
	}
	if _, ok := elem.(*ir.ByteType); ok {
		return
	}
	name, err := elemBaseName(elem)
	if err != nil {
		// Surface the typed error at the pre-scan point so unsupported
		// element types fail fast (e.g. slice-of-slice in Phase 2).
		// Without this, the eventual instantiation block would silently
		// omit the offending type and the per-call emit later would
		// report a more confusing "cannot determine instantiation"
		// secondary failure.
		e.fail(err)
		return
	}
	if _, present := e.sliceElems[name]; !present {
		e.sliceElems[name] = elem
		e.sliceElemOrder = append(e.sliceElemOrder, name)
	}
}

// detectHandlerAccess implements the Phase 7 needsHandlerAccess
// pre-scan: `http.HandleFunc(p, fn)` lowers to `Handle_Func (p,
// fn'Access)`; fn'Access to the library-level Handler_Func is only
// legal when fn is a library-level subprogram, so a package main file
// with such a call must use the Main_Types layout (siblings at library
// level) rather than nesting them in procedure Main.
func (e *emitter) detectHandlerAccess(c *ir.Call) {
	sel, ok := c.Fun.(*ir.Selector)
	if !ok {
		return
	}
	if id, ok := sel.X.(*ir.Ident); ok {
		if pkg, ok := e.stdlibImports[id.Name]; ok && pkg == "Gada.Std.Http" &&
			sel.Sel == "ListenAndServe" {
			e.needsHTTPServerStop = true
		}
	}
	if sel.Sel != "HandleFunc" || len(c.Args) != 2 {
		return
	}
	id, ok := sel.X.(*ir.Ident)
	if !ok {
		return
	}
	if pkg, ok := e.stdlibImports[id.Name]; !ok || pkg != "Gada.Std.Http" {
		return
	}
	if _, ok := c.Args[1].(*ir.Ident); ok {
		e.needsHandlerAccess = true
	}
}

func (e *emitter) walkStmts(stmts []ir.Stmt) {
	for _, s := range stmts {
		e.walkStmt(s)
	}
}

func (e *emitter) walkStmt(s ir.Stmt) {
	switch s := s.(type) {
	case *ir.Assign:
		for _, x := range s.LHS {
			e.walkExpr(x)
		}
		for _, x := range s.RHS {
			e.walkExpr(x)
		}
	case *ir.If:
		e.walkStmt(s.Init)
		e.walkExpr(s.Cond)
		e.walkStmts(s.Then)
		e.walkStmts(s.Else)
	case *ir.For:
		e.walkStmt(s.Init)
		e.walkExpr(s.Cond)
		e.walkStmt(s.Post)
		e.walkStmts(s.Body)
	case *ir.Return:
		for _, x := range s.Results {
			e.walkExpr(x)
		}
	case *ir.Call:
		e.detectHandlerAccess(s)
		e.walkExpr(s.Fun)
		for _, x := range s.Args {
			e.walkExpr(x)
		}
	case *ir.ExprStmt:
		e.walkExpr(s.X)
	case *ir.BuiltinCall:
		if s.Name == "panic" || s.Name == "recover" {
			e.needsCorePanic = true
		}
		// len(os.Args) lowers through Gada.Std.Strings from ANY
		// expression position (if-cond, binop, ...), not just head
		// defines — the pre-scan sees every expression.
		if s.Name == "len" && len(s.Args) == 1 {
			if sel, ok := s.Args[0].(*ir.Selector); ok {
				if xid, ok := sel.X.(*ir.Ident); ok && xid.Name == "os" &&
					sel.Sel == "Args" {
					if _, ok := e.stdlibImports["os"]; ok {
						e.needsStdStrings = true
					}
				}
			}
		}
		for _, x := range s.Args {
			e.walkExpr(x)
		}
	case *ir.RangeStmt:
		e.walkExpr(s.X)
		e.walkStmts(s.Body)
	case *ir.TypeSwitch:
		e.walkExpr(s.X)
		for _, c := range s.Cases {
			// A `case error:` arm names Gada.Std.Errors.Error_Access.
			e.noteErrorType(c.Type)
			e.walkStmts(c.Body)
		}
	case *ir.DeferStmt:
		e.needsCoreDefer = true
		e.walkStmt(s.Call)
	case *ir.GoStmt:
		e.needsAsyncScheduler = true
		// A non-empty argument list switches on the closure-capture
		// scaffolding (and its extra with-clauses). go-with-args carries
		// the args by value through a per-spawn heap record — see
		// emitGoClosureWithArgs.
		if goCallArgCount(s) > 0 {
			e.needsGoArgs = true
		}
		// File-wide monotonic numbering. The pre-walk visits every
		// subprogram in `Decls` order and recurses into bodies depth-first,
		// so `len(e.goIndex) + 1` produces a stable index per AST node.
		// emitGoClosuresAndDecl and emitStmt's GoStmt arm both look up by
		// pointer rather than by counting again — closure names stay tied
		// to AST identity even if a future function-literal pass walks the
		// tree in a different order.
		if _, seen := e.goIndex[s]; !seen {
			e.goIndex[s] = len(e.goIndex) + 1
			e.goOrder = append(e.goOrder, s)
			e.goOwner[s] = e.walkFn
		}
		e.walkStmt(s.Call)
	case *ir.ChanSend:
		// The chan operand's element type is what triggers the
		// `Channels_Of_<T>` instantiation. recordChanElem fires when
		// emit walks the *declaration* (param type or `make` literal),
		// not the use site, so the send itself only contributes its
		// nested expressions — recordTypeInTree on Chan is unnecessary
		// here because the chan was already declared somewhere.
		e.walkExpr(s.Chan)
		e.walkExpr(s.Value)
	case *ir.SelectStmt:
		if len(s.Cases) == 0 {
			e.emptySelect = true
		}
		// Each non-Default case carries a chan operand (an Ident)
		// whose element type drives the Selectors_Of_<T>
		// instantiation. Resolve via chanIdentTypes (populated by
		// collectSliceElems's pre-scan over function params and
		// head-of-body chan-make defines). v1's runtime requires a
		// single Element_Type per select, but enforcing that rule
		// lives in sub-item (d)'s emit-time check — recording
		// every non-Default case's element here is correct because
		// the recordSelectorElem helper deduplicates by Ada base
		// name.
		for _, c := range s.Cases {
			if c.Kind != ir.SelectCaseDefault {
				if id, ok := c.Chan.(*ir.Ident); ok {
					if t, present := e.chanIdentTypes[id.Name]; present {
						e.recordSelectorElem(t)
					}
				}
				e.walkExpr(c.Chan)
			}
			if c.Kind == ir.SelectCaseSend {
				e.walkExpr(c.Value)
			}
			e.walkStmts(c.Body)
		}
	case nil:
		// optional Init/Post on bare for {}.
	}
}

func (e *emitter) walkExpr(x ir.Expr) {
	switch x := x.(type) {
	case *ir.SliceLit:
		e.recordSliceElem(x.Elem)
		e.recordTypeInTree(x.Elem)
		for _, el := range x.Elems {
			e.walkExpr(el)
		}
	case *ir.MakeChan:
		// `make (chan T, …)` triggers a `Channels_Of_<T>` instantiation
		// at the top of the file; record both the element-type seam
		// (drives the instantiation list) and any nested types it
		// would need to reach (e.g. `chan []int` would record the
		// inner []int's slice instantiation too).
		e.recordChanElem(x.Elem)
		e.recordTypeInTree(x.Elem)
		if x.Capacity != nil {
			e.walkExpr(x.Capacity)
		}
	case *ir.MakeSlice:
		// Phase 7: `make ([]byte, N)` rides Gada.Std.Bytes.Byte_Slice
		// (needsStdBytes); other element types record their slice
		// instantiation seam like a slice literal.
		if _, isByte := x.Elem.(*ir.ByteType); isByte {
			e.needsStdBytes = true
		} else {
			e.recordSliceElem(x.Elem)
			e.recordTypeInTree(x.Elem)
		}
		if x.Len != nil {
			e.walkExpr(x.Len)
		}
	case *ir.ChanRecv:
		// `<-c` doesn't itself declare an element type — its operand
		// (a chan-typed Ident) was registered when the chan was
		// declared (param type or `make` literal). Just walk the
		// operand so any nested expressions inside are visited.
		e.walkExpr(x.Chan)
	case *ir.ZeroVal:
		// `var x T` — named types need no per-file instantiation.
		if nt, ok := x.Type.(*ir.NamedType); ok {
			if nt.Name == "Duration" {
				if _, ok := e.stdlibImports["time"]; ok {
					e.needsTimeDurationOps = true
				}
			}
		} else {
			e.recordTypeInTree(x.Type)
		}
	case *ir.Call:
		// Call args are expressions too — the pre-scan must see them
		// (e.g. `time.After(200 * time.Millisecond)` sets the Duration
		// use-type flag from inside the arg list).
		e.detectHandlerAccess(x)
		e.walkExpr(x.Fun)
		for _, a := range x.Args {
			e.walkExpr(a)
		}
	case *ir.MapLit:
		e.recordMapPair(&ir.MapType{Key: x.Key, Value: x.Value})
		e.recordTypeInTree(x.Key)
		e.recordTypeInTree(x.Value)
		for _, ent := range x.Entries {
			e.walkExpr(ent.Key)
			e.walkExpr(ent.Value)
		}
	case *ir.IndexExpr:
		e.walkExpr(x.X)
		e.walkExpr(x.Index)
	case *ir.SliceExpr:
		e.walkExpr(x.X)
		e.walkExpr(x.Low)
		e.walkExpr(x.High)
	case *ir.BuiltinCall:
		if x.Name == "bytes" {
			// Phase 7: []byte(s) conversion needs the Bytes package.
			e.needsStdBytes = true
		}
		if x.Name == "len" && len(x.Args) == 1 {
			if sel, ok := x.Args[0].(*ir.Selector); ok {
				if xid, ok := sel.X.(*ir.Ident); ok && xid.Name == "os" &&
					sel.Sel == "Args" {
					if _, ok := e.stdlibImports["os"]; ok {
						e.needsStdStrings = true
					}
				}
			}
		}
		if x.Name == "panic" || x.Name == "recover" {
			e.needsCorePanic = true
		}
		for _, a := range x.Args {
			e.walkExpr(a)
		}
	case *ir.BinOp:
		e.walkExpr(x.X)
		e.walkExpr(x.Y)
	case *ir.UnaryOp:
		e.walkExpr(x.X)
	case *ir.FuncLit:
		// A literal's body is part of the program: its instantiations,
		// with-clauses and go statements count like any other.
		for _, p := range append(append([]*ir.Param{}, x.Params...), x.Results...) {
			e.recordTypeInTree(p.Type)
		}
		e.walkStmts(x.Body)
	case *ir.TypeAssert:
		// `x.(error)` names Gada.Std.Errors.Error_Access even in a
		// program that never imports errors (a recovered runtime
		// error asserted to error).
		e.noteErrorType(x.Type)
		e.walkExpr(x.X)
	case *ir.Convert:
		if _, toStr := x.To.(*ir.StringType); toStr {
			e.needsCoreUTF8 = true // string(r) → Encode_Rune
		}
		e.walkExpr(x.X)
	case *ir.Selector:
		// A `time.<Unit>` constant or Duration-typed reference means
		// emitted code will need Duration's predefined operators.
		if id, ok := x.X.(*ir.Ident); ok && id.Name == "time" {
			switch x.Sel {
			case "Nanosecond", "Microsecond", "Millisecond", "Second",
				"Minute", "Hour", "Duration":
				if _, ok := e.stdlibImports["time"]; ok {
					e.needsTimeDurationOps = true
				}
			}
		}
		e.walkExpr(x.X)
	}
}

// collectWiths returns the with-clause lines for the file, in emission
// order. run() prints them for the single-unit shapes; emitMainUnits
// reuses them per emitted unit.
func (e *emitter) collectWiths() []string {
	var withs []string
	add := func(s string) { withs = append(withs, s) }
	// Every Go integer is a Gada.Core.Ints type (ADR-0012); the use
	// clause makes their wrapping operators directly visible, so
	// emitted arithmetic is plain `A + B`. Emitted code names the types
	// fully qualified (adaInt), so a user type called Int cannot
	// capture them.
	add("with " + intsUnit + "; use " + intsUnit + ";")
	if e.needsCoreIO {
		add("with Gada.Core.IO; use Gada.Core.IO;")
	}
	if len(e.sliceElemOrder) > 0 {
		add("with Gada.Core.Slices;")
	}
	if len(e.mapPairOrder) > 0 {
		add("with Gada.Core.Maps;")
		add("with Gada.Core.Hash;")
	}
	if len(e.chanElemOrder) > 0 {
		add("with Gada.Async.Channels.Bounded;")
	}
	if len(e.selectorElemOrder) > 0 {
		add("with Gada.Async.Selector;")
	}
	if e.needsCoreDefer {
		add("with Gada.Core.Defer;")
	}
	if e.needsCoreUTF8 {
		add("with Gada.Core.UTF8;")
	}
	if e.needsCorePanic {
		add("with Gada.Core.Panic;")
		add("with Gada.Std.Any_Values;")
	}
	if e.pkgName == "main" && e.needsMainHandler() {
		add("with Gada.Core.Process;")
	}
	if e.needsAsyncScheduler || e.emptySelect || e.needsDeadlockDetection() {
		add("with Gada.Async.Scheduler;")
	}
	if e.needsReflect {
		add("with Gada.Reflect.Types;")
		add("with Gada.Reflect.Registry;")
	}
	if e.needsIfaceReg {
		add("with Gada.Reflect.Interfaces;")
	}
	if e.needsGoArgs {
		// `go f(x, y)` lowers to a per-spawn heap closure: an Unchecked_
		// Conversion each way between the closure-access type and the
		// scheduler's opaque System.Address payload, plus an Unchecked_
		// Deallocation so the worker reclaims the block after unpacking.
		add("with Ada.Unchecked_Conversion;")
		add("with Ada.Unchecked_Deallocation;")
		add("with System;")
		// The record is allocated from the collector's scanned pool: it
		// carries slices and maps from the spawn site to a goroutine that
		// may not have started yet, and on the Ada heap those pointers
		// would be invisible to the collector.
		add("with Gada.Core.Memory.Pools;")
	}
	if e.needsUnbounded {
		add("with Ada.Strings.Unbounded;")
	}
	if e.needsStdErrors {
		// use type makes the access type's = / /= directly visible
		// for `err /= null` comparisons in emitted code.
		add("with Gada.Std.Errors; use type Gada.Std.Errors.Error_Access;")
	}
	if e.needsStdBytes {
		add("with Gada.Std.Bytes;")
	}
	if e.needsStdStrings {
		add("with Gada.Std.Strings;")
	}
	// Stdlib imports, sorted by Ada package name for deterministic
	// output regardless of Go import declaration order.
	if len(e.stdlibImports) > 0 {
		pkgs := make([]string, 0, len(e.stdlibImports))
		for _, p := range e.stdlibImports {
			pkgs = append(pkgs, p)
		}
		sort.Strings(pkgs)
		for _, p := range pkgs {
			if p == "Gada.Std.Time" {
				if e.needsTimeDurationOps {
					// Duration arithmetic (`200 * time.Millisecond`)
					// needs the derived type's predefined operators
					// directly visible.
					add("with Gada.Std.Time; use type Gada.Std.Time.Duration;")
				} else {
					add("with Gada.Std.Time;")
				}
			} else {
				add("with " + p + ";")
			}
		}
	}
	return withs
}

func (e *emitter) run() error {
	e.collectRecoverFuncs()
	// Pre-pass over every subprogram so with-driving flags that
	// populateLocals sets (needsUnbounded for local string vars,
	// 2-LHS string out-call results) are known before the with-clause
	// is printed. emitSubprogram / emitMainProc re-run populateLocals
	// per subprogram, which resets the per-subprogram maps.
	for _, d := range e.file.Decls {
		if fn, ok := d.(*ir.Function); ok {
			e.prepassFunc(fn)
			// Function literals are subprograms too (closure.go); they
			// see the enclosing function's variables.
			outer := copyTypes(e.localTypes)
			outerUnb := copyBools(e.unboundedStrings)
			for _, fl := range funcLits(fn.Body) {
				e.outerLocals, e.outerUnbounded = outer, outerUnb
				e.prepassFunc(e.litFunc(fl))
			}
			e.outerLocals, e.outerUnbounded = nil, nil
		}
	}
	withs := e.collectWiths()
	// A `package main` file that declares interface types cannot nest
	// them in `procedure Main` — Ada only allows abstract/dispatching
	// subprograms in a package spec/body, not in a subprogram body — so
	// emit three units: a spec (types + abstract op specs + overriding
	// specs + plain-function specs), a body (subprogram bodies +
	// metadata elaboration), and the Main procedure itself.
	if e.pkgName == "main" && (e.fileHasInterfaces() || e.needsHandlerAccess) {
		e.emitMainUnits(withs)
		return e.err
	}
	for _, w := range withs {
		e.println(w)
	}
	if len(withs) > 0 {
		e.println("")
	}
	if e.pkgName == "main" {
		e.emitMainProcedure()
	} else {
		e.emitPackageBody()
	}
	return e.err
}

// prepassFunc records what fn's emission will need before any unit is
// printed (run).
func (e *emitter) prepassFunc(fn *ir.Function) {
	e.populateLocals(fn)
	e.prescanDefines(fn.Body)
	// A panic frame keeps an unnamed string result in an
	// Unbounded_String slot (anyval.go).
	if len(fn.Results) == 1 && !hasNamedResults(fn) && len(collectDefers(fn.Body)) > 0 {
		if _, isStr := fn.Results[0].Type.(*ir.StringType); isStr {
			e.needsUnbounded = true
		}
	}
	// An `error` in a signature also names
	// Gada.Std.Errors.Error_Access.
	for _, p := range append(append([]*ir.Param{}, fn.Params...), fn.Results...) {
		e.noteErrorType(p.Type)
	}
	// Phase 7 item 2b: rewrite struct-typed json.Marshal /
	// json.Unmarshal calls to generated per-struct procedures
	// (localTypes is populated for fn right above).
	e.rewriteJSONStructCalls(fn)
}

// emitSliceInstantiations writes one `package Slices_Of_<T> is new
// Gada.Core.Slices (Element_Type => <T>);` line per distinct element
// type collected in collectSliceElems. The element-name keys are
// already the elemBaseName output (recordSliceElem keys them), so no
// re-derivation is needed here. Caller owns indent depth; output is
// unconditional once sliceElemOrder is non-empty. The
// Element_Is_Atomic formal stays at its default of False — Phase 2
// is correctness-first; the atomic-allocator optimisation flips on
// when type-info plumbing in a later phase can prove element types
// are pointer-free.
func (e *emitter) emitSliceInstantiations() {
	for _, k := range e.sliceElemOrder {
		e.println("package Slices_Of_" + k +
			" is new Gada.Core.Slices (Element_Type => " + adaOfBase(k) + ");")
	}
}

// emitChannelInstantiations writes one
// `package Channels_Of_<T> is new Gada.Async.Channels.Bounded (Element_Type => <T>, Default_Element => <zero>);`
// line per distinct chan element type collected in chanElemOrder.
// Default_Element is the element type's Go zero (zeroLiteralOf, the
// same literal the matching Selectors_Of_<T> passes, so the selector's
// formal package statically matches): a receive from a closed, drained
// channel must deliver it, and the runtime cannot synthesise one for a
// private formal.
// Channels are always Bounded in Phase 3 — `make (chan T)`
// (unbuffered) lowers to Bounded.Make (1) per the runtime spec; a
// future Channels.Synchronous / Channels.Unbuffered package would
// need a parallel chanElemOrder split, which we defer until any
// real corpus distinguishes the two.
func (e *emitter) emitChannelInstantiations() {
	for _, k := range e.chanElemOrder {
		e.println("package Channels_Of_" + k +
			" is new Gada.Async.Channels.Bounded (Element_Type => " + adaOfBase(k) +
			", Default_Element => " + zeroLiteralOf(e.chanElems[k]) + ");")
	}
}

// emitSelectorInstantiations writes one
// `package Selectors_Of_<T> is new Gada.Async.Selector (...)` block
// per distinct element type recorded by walkStmt's SelectStmt arm.
// The generic's three formals — Element_Type, Default_Element, and
// Bnd (the matching Channels_Of_<T> instantiation) — bind to the
// corresponding chan element type's natural zero (driven by
// zeroLiteralOf) and the already-emitted Channels_Of_<T> package.
// Reading like the runtime spec it instantiates is intentional: the
// per-formal `=>` alignment + line-per-parameter shape mirrors
// emitMapInstantiations, which set the convention.
func (e *emitter) emitSelectorInstantiations() {
	for _, k := range e.selectorElemOrder {
		elem := e.selectorElems[k]
		e.println("package Selectors_Of_" + k + " is new Gada.Async.Selector")
		e.println("  (Element_Type    => " + adaOfBase(k) + ",")
		e.println("   Default_Element => " + zeroLiteralOf(elem) + ",")
		e.println("   Bnd             => Channels_Of_" + k + ");")
	}
}

// emitMapInstantiations writes one
// `package Maps_Of_<K>_To_<V> is new Gada.Core.Maps (...)` block per
// distinct (K, V) pair collected by the pre-scan. The Hash formal is
// the matching Gada.Core.Hash plug-in; the Default_Value matches
// Go's zero value for V (0 / False / 0.0). The "=" formal binds to
// the predefined operator by default — overridden only when V grows
// to user-defined types in a later phase.
func (e *emitter) emitMapInstantiations() {
	for _, key := range e.mapPairOrder {
		m := e.mapPairs[key]
		kName, vName, hash, def := mapPairAdaParts(m)
		// Multi-line aggregate is the showcase form: one parameter
		// per line, aligned column for the "=>" — reads like the
		// runtime spec it instantiates.
		e.println("package Maps_Of_" + key + " is new Gada.Core.Maps")
		e.println("  (Key_Type      => " + kName + ",")
		e.println("   Value_Type    => " + vName + ",")
		e.println("   Hash          => " + hash + ",")
		e.println("   Default_Value => " + def + ");")
	}
}

// mapPairKey returns the canonical "<KName>_To_<VName>" suffix used
// for the Maps_Of_… package instantiation. Both K and V must be
// supported map-key/value base types (Phase 2 = Integer, Boolean,
// Long_Float). String requires Unbounded_String wrapping and
// SipHash-1-3, both deferred to Phase 4 — `docs/imperfections.md`
// tracks the lift.
func mapPairKey(m *ir.MapType) (string, error) {
	kName, err := mapKeyBaseName(m.Key)
	if err != nil {
		return "", err
	}
	vName, err := mapValueBaseName(m.Value)
	if err != nil {
		return "", err
	}
	return kName + "_To_" + vName, nil
}

// mapPairAdaParts returns (K, V, Hash, Default_Value) Ada strings for
// m's (K, V) pair. Pre-validated: the caller has already accepted
// the pair via recordMapPair, so this only covers the
// Phase-2-supported types.
func mapPairAdaParts(m *ir.MapType) (string, string, string, string) {
	kBase, _ := mapKeyBaseName(m.Key)
	vBase, _ := mapValueBaseName(m.Value)
	return adaOfBase(kBase), adaOfBase(vBase),
		"Gada.Core.Hash.Hash_" + kBase,
		mapDefaultLiteral(m.Value)
}

// mapKeyBaseName accepts only types whose hash plug-in already ships
// in Gada.Core.Hash. String keys await Phase 4's SipHash-1-3 plus
// Unbounded_String wrapping.
func mapKeyBaseName(t ir.Type) (string, error) {
	switch t := t.(type) {
	case *ir.IntType:
		if t.Kind != "" {
			return "", fmt.Errorf("emit: map keys of type %s are not supported yet (Gada.Core.Hash has a hash for int only)", t.Kind)
		}
		return "Int", nil
	case *ir.BoolType:
		return "Boolean", nil
	case *ir.Float64Type:
		return "Long_Float", nil
	case *ir.StringType:
		return "", fmt.Errorf("emit: map keys of type string await Phase 4 (SipHash-1-3 + Unbounded_String)")
	}
	return "", fmt.Errorf("emit: unsupported map key type %T", t)
}

// mapValueBaseName accepts the same set as keys: the runtime's
// Value_Type generic formal is `is private` and so must be definite,
// which String is not. Once Unbounded_String wrapping lands the
// restriction lifts to "any definite Ada type".
func mapValueBaseName(t ir.Type) (string, error) {
	switch t := t.(type) {
	case *ir.IntType:
		return intsName(t), nil
	case *ir.BoolType:
		return "Boolean", nil
	case *ir.Float64Type:
		return "Long_Float", nil
	case *ir.StringType:
		return "", fmt.Errorf("emit: map values of type string await Phase 4 (Unbounded_String wrapping)")
	}
	return "", fmt.Errorf("emit: unsupported map value type %T", t)
}

// mapDefaultLiteral returns the Ada literal for Go's zero value of
// V. Used as the runtime generic's Default_Value formal so a `Get`
// on an absent key returns the matching zero (Go semantics).
func mapDefaultLiteral(v ir.Type) string {
	switch v.(type) {
	case *ir.IntType:
		return "0"
	case *ir.BoolType:
		return "False"
	case *ir.Float64Type:
		return "0.0"
	}
	// recordMapPair has already filtered unsupported value types via
	// mapValueBaseName, so this is unreachable on a well-formed run.
	return "0"
}

// mapPkgFor returns the "Maps_Of_K_To_V" prefix for a known map
// type. The MapType has already been validated by mapPairKey at
// pre-scan time, so any error here would indicate a programming
// bug — bubble it back so the test surface flags it.
func mapPkgFor(m *ir.MapType) (string, error) {
	key, err := mapPairKey(m)
	if err != nil {
		return "", err
	}
	return "Maps_Of_" + key, nil
}

// elemBaseName maps a slice-element IR type to its Ada base name —
// the suffix used by the per-element-type instantiation
// `Slices_Of_<base> is new Gada.Core.Slices (...)`.
//
// Phase 2 supports only the four basic element types. Slice-of-slice
// (`[][]T`) is rejected here because the emitter would need to
// dependency-order multiple instantiations (`Slices_Of_Integer`
// before `Slices_Of_Slices_Of_Integer`) and Phase 2's golden corpus
// does not exercise that shape; the rejection surfaces a clean
// error instead of letting a dotted Ada package name (which is
// illegal as an identifier) leak into emitted source. Map / struct
// / named-type elements lift in their own phase items.
func elemBaseName(t ir.Type) (string, error) {
	switch t := t.(type) {
	case *ir.IntType:
		return intsName(t), nil
	case *ir.StringType:
		return "String", nil
	case *ir.BoolType:
		return "Boolean", nil
	case *ir.Float64Type:
		return "Long_Float", nil
	}
	return "", fmt.Errorf("emit: unsupported slice element type %T", t)
}

// slicePkgFor returns the Slices_Of_<T> instantiation prefix for a
// slice whose element type is elem (e.g. *ir.IntType → "Slices_Of_Integer").
// Used by every slice-dispatching emit site (SliceLit / IndexExpr /
// SliceExpr / append / len / cap).
func slicePkgFor(elem ir.Type) (string, error) {
	// []string and []byte map to the Gada.Std vector packages (their
	// element types — String, Character — are not valid
	// Gada.Core.Slices element types, which must be definite and
	// uncontrolled).
	switch elem.(type) {
	case *ir.StringType:
		return "Gada.Std.Strings.String_Vectors", nil
	case *ir.ByteType:
		return "Gada.Std.Bytes.Byte_Vectors", nil
	}
	t, err := elemBaseName(elem)
	if err != nil {
		return "", err
	}
	return "Slices_Of_" + t, nil
}

// chanPkgFor returns the Channels_Of_<T> instantiation prefix for a
// channel whose element type is elem. Mirrors slicePkgFor; used by
// every channel-dispatching emit site (MakeChan / Send / Receive /
// Close / ChanType-as-decl).
func chanPkgFor(elem ir.Type) (string, error) {
	t, err := elemBaseName(elem)
	if err != nil {
		return "", err
	}
	return "Channels_Of_" + t, nil
}

// chanPkgForT is the emitter-aware variant: `chan time.Time` is not
// instantiated per-file — time.After/Tick hand out
// Gada.Std.Time.Time_Channels.Channel (a Boolean-element unbounded
// channel), so receives lower through that package. The special case
// fires only when the `time` import is present AND no local type named
// Time shadows it (bare-name IR types otherwise misroute).
func (e *emitter) chanPkgForT(elem ir.Type) (string, error) {
	if nt, ok := elem.(*ir.NamedType); ok && nt.Name == "Time" {
		if _, imported := e.stdlibImports["time"]; imported {
			if !e.localTypeNames["Time"] {
				return "Gada.Std.Time.Time_Channels", nil
			}
		}
	}
	return chanPkgFor(elem)
}

// nt2Name extracts the name of a NamedType (empty for other types).
func nt2Name(t ir.Type) string {
	if nt, ok := t.(*ir.NamedType); ok {
		return nt.Name
	}
	return ""
}

// syncTypeNames are the Gada.Std.Sync value types whose methods lower
// to protected dot-calls (`mu.Lock()` -> `Mu.Lock;`).
var syncTypeNames = map[string]bool{
	"Mutex": true, "RWMutex": true, "WaitGroup": true, "Once": true,
	"Cond": true,
}

// netTypeNames are the Gada.Std.Net types whose methods lower to
// dot-calls on the value (`ip.String()` -> `Ip.To_String`). The
// access-to-protected ones (Conn, Listener, Packet_Conn) get an
// explicit `.all` in the emitted call; IP is a plain record.
var netTypeNames = map[string]bool{
	"Conn": true, "Listener": true, "PacketConn": true, "IP": true,
}

var netAccessTypeNames = map[string]bool{
	"Conn": true, "Listener": true, "PacketConn": true,
}

// stdlibValueType maps a translated named type to its qualified Ada
// type when the corresponding stdlib import is present, so
// `var mu sync.Mutex` declares `Mu : Gada.Std.Sync.Mutex;`.
func (e *emitter) stdlibValueType(name string) (string, bool) {
	if _, ok := e.stdlibImports["sync"]; ok && syncTypeNames[name] {
		return "Gada.Std.Sync." + goNameToAdaMember(name), true
	}
	if _, ok := e.stdlibImports["time"]; ok {
		switch name {
		case "Duration":
			return "Gada.Std.Time.Duration", true
		case "Time":
			return "Gada.Std.Time.Time", true
		}
	}
	if _, ok := e.stdlibImports["net"]; ok && netTypeNames[name] {
		return "Gada.Std.Net." + goNameToAdaMember(name), true
	}
	if _, ok := e.stdlibImports["http"]; ok && httpTypeNames[name] {
		return "Gada.Std.Http." + goNameToAdaMember(name), true
	}
	// Phase 8 wave 4: the crypto ports' concrete types stand in for
	// the Go interface names (`mac := hmac.New(...)` has Go type
	// hash.Hash; the port returns Gada.Std.Crypto.Hmac.Hmac).
	if _, ok := e.stdlibImports["hmac"]; ok && name == "Hmac" {
		return "Gada.Std.Crypto.Hmac.Hmac", true
	}
	if _, ok := e.stdlibImports["aes"]; ok && name == "Block" {
		return "Gada.Std.Crypto.Aes.Block", true
	}
	if _, ok := e.stdlibImports["cipher"]; ok {
		switch name {
		case "Block":
			return "Gada.Std.Crypto.Aes.Block", true
		case "AEAD":
			return "Gada.Std.Crypto.Cipher.GCM", true
		}
	}
	return "", false
}

// cryptoReceiver maps a method-call selector `x.Member` to the Ada
// package + receiver when x is a local whose Go type is one of the
// wave-4 crypto interfaces (hash.Hash from hmac.New → Hmac, AEAD
// from cipher.NewGCM → GCM). The call lowers to the prefix form
// `Gada.Std.Crypto.Hmac.Write (Mac, Msg)` (the port types are plain
// records, not tagged, so dot-call syntax would not compile).
func (e *emitter) cryptoReceiver(s *ir.Selector) (recv, pkg string, ok bool) {
	id, ok := s.X.(*ir.Ident)
	if !ok {
		return "", "", false
	}
	nt, ok := e.localTypes[id.Name].(*ir.NamedType)
	if !ok {
		return "", "", false
	}
	switch nt.Name {
	case "Hmac":
		if _, imported := e.stdlibImports["hmac"]; imported {
			return id.Name, "Gada.Std.Crypto.Hmac", true
		}
	case "AEAD":
		if _, imported := e.stdlibImports["cipher"]; imported {
			return id.Name, "Gada.Std.Crypto.Cipher", true
		}
	}
	return "", "", false
}

// cryptoMethodCall renders `mac.Write(msg)` / `gcm.Seal(...)` as the
// prefix call on the port package. ok=false for any other shape.
func (e *emitter) cryptoMethodCall(c *ir.Call) (string, bool) {
	sel, ok := c.Fun.(*ir.Selector)
	if !ok {
		return "", false
	}
	recv, pkg, ok := e.cryptoReceiver(sel)
	if !ok {
		return "", false
	}
	callArgs := c.Args
	// Go's AEAD methods take a dst slice to append to; the port's
	// Seal/Open return/assign the result instead, so drop dst.
	if pkg == "Gada.Std.Crypto.Cipher" &&
		(sel.Sel == "Seal" || sel.Sel == "Open") && len(callArgs) == 4 {
		callArgs = callArgs[1:]
	}
	args := make([]string, 0, len(callArgs)+1)
	args = append(args, adaIdent(recv))
	for _, a := range callArgs {
		args = append(args, e.emitExpr(a))
	}
	return pkg + "." + goNameToAdaMember(sel.Sel) +
		" (" + strings.Join(args, ", ") + ")", true
}

// emitOutCallStmt renders a 2-LHS out-call statement
// `Pkg.Member (args…, L1, L2);`, routing method receivers on wave-4
// crypto values through the prefix form
// `Gada.Std.Crypto.Cipher.Open (Gcm, args…, L1, L2);`.
func (e *emitter) emitOutCallStmt(c *ir.Call, lhs []string) {
	// A Go `int` result comes back in the port's Ada Integer out
	// parameter (ADR-0012 decision 6): receive it in a temporary and
	// convert, since Gada.Core.Ints.Int is a distinct type.
	var tmps, assigns []string
	lhs = append([]string(nil), lhs...)
	// A user subprogram's out params are Go-typed, and so are those of
	// a port that carries int values.
	isPort := e.isPortCall(c) && !intValuePorts[e.emitExpr(c.Fun)]
	for i := range lhs {
		if isPort && i < len(c.ResultTypes) && isGoInt(c.ResultTypes[i]) {
			tmp := fmt.Sprintf("Gada_Rt_Int_%d", i+1)
			tmps = append(tmps, tmp+" : Integer;")
			assigns = append(assigns, lhs[i]+" := "+adaInt+" ("+tmp+");")
			lhs[i] = tmp
		}
	}
	if len(tmps) == 0 {
		e.emitOutCall(c, lhs)
		return
	}
	e.println("declare")
	e.indent++
	for _, t := range tmps {
		e.println(t)
	}
	e.indent--
	e.println("begin")
	e.indent++
	e.emitOutCall(c, lhs)
	for _, a := range assigns {
		e.println(a)
	}
	e.indent--
	e.println("end;")
}

// isPortCall reports whether c calls a stdlib port (a package
// function or a method on a port value), whose Ada profile uses the
// runtime's Integer rather than Go-typed parameters.
func (e *emitter) isPortCall(c *ir.Call) bool {
	sel, ok := c.Fun.(*ir.Selector)
	if !ok {
		return false
	}
	if id, ok := sel.X.(*ir.Ident); ok {
		if _, ok := e.stdlibImports[id.Name]; ok {
			return true
		}
	}
	_, _, ok = e.cryptoReceiver(sel)
	return ok
}

// isGoInt reports whether t is Go `int` (not a sized kind).
func isGoInt(t ir.Type) bool {
	it, ok := t.(*ir.IntType)
	return ok && it.Kind == ""
}

// emitOutCall prints the out-parameter procedure call itself.
func (e *emitter) emitOutCall(c *ir.Call, lhs []string) {
	args := make([]string, 0, len(c.Args)+1+len(lhs))
	if sel, ok := c.Fun.(*ir.Selector); ok {
		if recv, pkg, ok2 := e.cryptoReceiver(sel); ok2 {
			callArgs := c.Args
			if pkg == "Gada.Std.Crypto.Cipher" &&
				(sel.Sel == "Seal" || sel.Sel == "Open") &&
				len(callArgs) == 4 {
				callArgs = callArgs[1:] // drop Go's dst append target
			}
			args = append(args, adaIdent(recv))
			for _, a := range callArgs {
				args = append(args, e.emitExpr(a))
			}
			args = append(args, lhs...)
			e.println(pkg + "." + goNameToAdaMember(sel.Sel) +
				" (" + strings.Join(args, ", ") + ");")
			return
		}
	}
	args = append(append(args, e.stdlibCallArgs(c)...), lhs...)
	e.println(e.emitExpr(c.Fun) + " (" + strings.Join(args, ", ") + ");")
}

// httpTypeNames are the Gada.Std.Http types whose declarations lower to
// the port's Ada types when the net/http import is present.
var httpTypeNames = map[string]bool{
	"ResponseWriter": true, "Request": true,
	"Response": true, "Client": true,
}

// bitSizeArg locates Go's trailing `bitSize int` argument for the
// stdlib members whose Ada ports drop it (Go float64 is the only float
// type the compiler maps, so the ports have no bitSize parameter):
// fully qualified Ada member -> index of the argument in the Go call.
var bitSizeArg = map[string]int{
	"Gada.Std.Strconv.Parse_Float":  1, // ParseFloat(s, bitSize)
	"Gada.Std.Strconv.Format_Float": 3, // FormatFloat(f, fmt, prec, bitSize)
}

// intValuePorts are the stdlib members whose Go int parameters and
// results carry values rather than indices or lengths. Their ports take
// Gada.Core.Ints.Int itself (ADR-0012 decision 6 converts to Integer
// only where the range check is Go's own index panic): strconv.Itoa
// (1 << 40) and strconv.Atoi("5000000000") must succeed as in Go.
var intValuePorts = map[string]bool{
	"Gada.Std.Strconv.Itoa": true,
	"Gada.Std.Strconv.Atoi": true,
}

// stdlibCallArgs renders a stdlib call's Go arguments as Ada actuals,
// dropping the bitSize argument the ports do not take. Only the
// constant 64 is accepted there: 32 would need float32, which the
// compiler does not map yet, so it fails loudly rather than silently
// formatting at double precision.
func (e *emitter) stdlibCallArgs(c *ir.Call) []string {
	drop := -1
	if i, ok := bitSizeArg[e.emitExpr(c.Fun)]; ok && i < len(c.Args) {
		lit, isLit := c.Args[i].(*ir.Lit)
		switch {
		case isLit && lit.Kind == ir.LitInt && lit.Value == "64":
			drop = i
		case isLit && lit.Kind == ir.LitInt && lit.Value == "32":
			e.fail(fmt.Errorf("emit: bitSize 32 (float32) is not supported yet; only 64 is"))
		default:
			e.fail(fmt.Errorf("emit: bitSize must be the constant 64"))
		}
	}
	args := make([]string, 0, len(c.Args))
	for i, a := range c.Args {
		if i == drop {
			continue
		}
		arg := e.emitExpr(a)
		if i < len(c.ParamTypes) && isGoInt(c.ParamTypes[i]) &&
			!intValuePorts[e.emitExpr(c.Fun)] {
			// The ports take Ada Integer for Go int (ADR-0012
			// decision 6); a value outside it raises, Go's
			// out-of-range panic.
			arg = rtInt(arg)
		}
		args = append(args, arg)
	}
	return args
}

// emitCallExpr renders a stdlib package call `Pkg.Member (args…)` (no
// parentheses for a nullary call), shared by statement and expression
// position.
func (e *emitter) emitCallExpr(c *ir.Call) string {
	fun := e.emitExpr(c.Fun)
	args := e.stdlibCallArgs(c)
	call := fun
	if len(args) > 0 {
		call = fun + " (" + strings.Join(args, ", ") + ")"
	}
	if len(c.ResultTypes) == 1 && e.isPortCall(c) {
		if it, ok := c.ResultTypes[0].(*ir.IntType); ok {
			// A port returns Integer for Go int and Interfaces'
			// types for the sized kinds; a value conversion makes it
			// the Gada.Core.Ints type (ADR-0012 decision 6).
			call = intsUnit + "." + intsName(it) + " (" + call + ")"
		}
	}
	return call
}

// httpAccessTypeNames are the http types that are access-to-protected
// (methods lower with an explicit `.all`).
var httpAccessTypeNames = map[string]bool{
	"ResponseWriter": true,
}

// httpMethodCall renders a method call on a Gada.Std.Http-typed local:
// `w.Write(b)` -> `W.all.Write`. Same misroute guards as netMethodCall.
func (e *emitter) httpMethodCall(s *ir.Selector) (string, bool) {
	id, ok := s.X.(*ir.Ident)
	if !ok {
		return "", false
	}
	if _, httpImported := e.stdlibImports["http"]; !httpImported {
		return "", false
	}
	nt, ok := e.localTypes[id.Name].(*ir.NamedType)
	if !ok || !httpTypeNames[nt.Name] {
		return "", false
	}
	if e.localTypeNames[nt.Name] {
		return "", false
	}
	member := adaIdent(s.Sel)
	if netAccessTypeNames[nt.Name] || httpAccessTypeNames[nt.Name] {
		return e.emitExpr(s.X) + ".all." + member, true
	}
	return e.emitExpr(s.X) + "." + member, true
}

// println writes a single line, prefixed with the current indent
// (three spaces per level — matches the runtime style). An empty
// string emits a bare newline with no indentation, used for the
// blank lines that separate sections.
func (e *emitter) println(s string) {
	if s == "" {
		e.buf.WriteByte('\n')
		return
	}
	prefix := strings.Repeat("   ", e.indent)
	line := prefix + s
	// The runtime gpr compiles with -gnatyy, whose style checks include
	// the 80-column limit — emitted lines must wrap. Ada is free-format,
	// so breaking at any space outside a string/char literal is always
	// legal; continuation lines get two extra indent levels.
	if len(line) <= maxLineCol {
		e.buf.WriteString(line)
		e.buf.WriteByte('\n')
		return
	}
	cont := prefix + "      "
	for len(line) > maxLineCol {
		brk := wrapBreakPoint(line)
		if brk <= 0 || len(cont)+len(line)-brk-1 >= len(line) {
			// No legal break found, or the only one sits inside the
			// continuation indent (a long string literal): breaking
			// would not shorten the line and would loop forever.
			// Emit as-is and let gnat complain.
			break
		}
		e.buf.WriteString(line[:brk])
		e.buf.WriteByte('\n')
		line = cont + line[brk+1:]
	}
	e.buf.WriteString(line)
	e.buf.WriteByte('\n')
}

// maxLineCol is the -gnatyy 80-column style limit the runtime gpr
// enforces on emitted Ada.
// intsUnit is the runtime unit declaring Go's integer types and their
// wrapping operators (docs/adr/0012-integer-overflow-semantics.md). It
// is the one place the ADR's -mode=spark switch (decision 7: checked
// signed operators, overflow a proof obligation) would change; the
// compiler has no -mode=spark yet.
const intsUnit = "Gada.Core.Ints"

// adaInt is Go `int`: word-sized, wrapping (ADR-0012 decision 6).
const adaInt = intsUnit + ".Int"

const maxLineCol = 80

// wrapBreakPoint returns the index of the last space at or before
// maxLineCol that is outside any string literal (with "" escapes) or
// character literal ('x' / doubled ”), or -1 if there is none
// (including comment lines, which must never break). Callers must
// not break inside a literal, and a space is always a legal token
// boundary in Ada.
func wrapBreakPoint(line string) int {
	// A comment line (`-- …`) must never be wrapped: the continuation
	// would fall outside the comment and be invalid Ada. Report no
	// break so println emits the line as-is.
	if strings.HasPrefix(strings.TrimLeft(line, " "), "--") {
		return -1
	}
	inStr := false
	best := -1
	for i := 0; i < len(line) && i <= maxLineCol; i++ {
		c := line[i]
		switch {
		case inStr:
			if c == '"' {
				if i+1 < len(line) && line[i+1] == '"' {
					i++ // escaped quote inside a string literal
				} else {
					inStr = false
				}
			}
		case c == '"':
			inStr = true
		case c == '\'':
			// Character literal ('x') if a closing quote follows the
			// next char; otherwise an attribute prefix (X'Image) —
			// only spaces matter, and neither contains a breakable
			// space before the literal closes.
			if i+2 < len(line) && line[i+2] == '\'' {
				i += 2
			}
		case c == ' ':
			best = i
		}
	}
	return best
}

func (e *emitter) fail(err error) {
	if e.err == nil {
		e.err = err
	}
}

// findMain returns the file's `func main()` (no params, no results)
// if any; otherwise nil. Only useful when pkgName == "main".
func (e *emitter) findMain() *ir.Function {
	for _, d := range e.file.Decls {
		fn, ok := d.(*ir.Function)
		if !ok {
			continue
		}
		if fn.Name == "main" && len(fn.Params) == 0 && len(fn.Results) == 0 {
			return fn
		}
	}
	return nil
}

// mainLayout is the gathered shape of a Go `package main` file: the
// main function, its sibling subprograms (plain functions plus
// overriding method bodies), and main's own split body.
type mainLayout struct {
	main                *ir.Function
	others              []*ir.Function
	decls               []*ir.Assign
	body                []ir.Stmt
	defers              []*ir.DeferStmt
	gos                 []*ir.GoStmt
	usesPanic           bool
	defersInsideWrapper bool
}

func (e *emitter) gatherMain() mainLayout {
	main := e.findMain()
	overridingMain := overridingMethods(e.file.Decls)
	var others []*ir.Function
	for _, d := range e.file.Decls {
		fn, ok := d.(*ir.Function)
		if !ok {
			// Type decls feed the metadata prologue, package vars
			// emitGlobalVars.
			continue
		}
		if fn.Receiver != nil {
			// An overriding method emits its body as a sibling subprogram
			// (item 5c); a non-overriding method stays reflect-only.
			if overridingMain[fn] {
				others = append(others, fn)
			}
			continue
		}
		if fn != main {
			others = append(others, fn)
		}
	}
	var l mainLayout
	if main != nil {
		main = hoistDeferCaptures(main, e.readsPackageInit)
	}
	l.main = main
	l.others = others
	if main != nil {
		l.decls, l.body = splitDecls(main.Body, e.readsPackageInit)
		l.defers = collectDefers(main.Body)
		l.gos = collectGoStmts(main.Body)
		l.usesPanic = bodyUsesPanicOrRecover(main.Body)
	}
	// Same layering rule as emitSubprogram: when a function combines
	// `defer` with `panic`/`recover`, the Defer_Block declarations must
	// live inside the begin..end the exception handler wraps so they
	// finalise (and `recover()` pops the panic) before the handler
	// matches.
	// Go main-return exit (Gada.Core.Process.Exit_Main) terminates
	// the process at once, skipping Main's own finalization — so main's
	// Defer_Blocks must live in the inner block too, where they run
	// before the exit call.
	// Every Go main now carries the outer exception handler
	// (needsMainHandler), and that handler ends the process
	// (Unhandled / Unhandled_Panic exit 2) before Main's own
	// declarative part is finalised — so main's Defer_Blocks must
	// always live in the inner block, where an escaping panic or
	// runtime error finalises them (Go runs main's defers before the
	// crash report) before the handler matches.
	l.defersInsideWrapper = len(l.defers) > 0 && e.needsMainHandler()
	return l
}

// readsPackageInit reports whether main's head define a may observe
// package initialisation: the program initialises package state at run
// time (call-initialised vars, init funcs) and a's initialiser reads a
// package var or calls a function (which may read one). Main's
// declarative part elaborates before its body runs that
// initialisation, so such a define must stay in the body.
func (e *emitter) readsPackageInit(a *ir.Assign) bool {
	if len(e.globalInits) == 0 && len(e.initFuncs()) == 0 {
		return false
	}
	return exprAny(&ir.Call{Args: a.RHS}, func(x ir.Expr) bool {
		switch x := x.(type) {
		case *ir.Call:
			return x.Fun != nil
		case *ir.Ident:
			_, global := e.globalTypes[x.Name]
			return global
		}
		return false
	})
}

// mainHeadFlag is True while main's head defines elaborate (wrapDecls
// in emitMainProc).
const mainHeadFlag = "Gada_Main_Head"

// declsMayRaise reports whether any head define's initialiser can raise
// at run time: it calls a function, indexes, slices, asserts, divides,
// shifts, receives, dereferences or panics. Literals, plain names,
// wrapping arithmetic, conversions (integer conversions wrap) and the
// other builtins cannot.
func declsMayRaise(e *emitter, decls []*ir.Assign) bool {
	for _, a := range decls {
		for _, x := range a.RHS {
			if exprAny(x, e.mayRaise) {
				return true
			}
		}
	}
	return false
}

func (e *emitter) mayRaise(x ir.Expr) bool {
	switch x := x.(type) {
	case *ir.Call, *ir.IndexExpr, *ir.SliceExpr, *ir.TypeAssert,
		*ir.ChanRecv, *ir.MakeSlice:
		return true
	case *ir.BuiltinCall:
		// len, cap, append, recover, delete and the []byte/string
		// conversions cannot fail; panic is the one that raises.
		return x.Name == "panic"
	case *ir.BinOp:
		switch x.Op {
		case "/", "%", "<<", ">>":
			return true
		}
	case *ir.Selector:
		if id, ok := x.X.(*ir.Ident); ok {
			if _, isPkg := e.stdlibImports[id.Name]; isPkg {
				return false
			}
			_, isPtr := e.localTypes[id.Name].(*ir.PointerType)
			return isPtr
		}
		return true
	}
	return false
}

// needsProcessExit reports whether the generated main must end the
// process explicitly when main returns (Go semantics, ADR-0011): the
// program owns runtime tasks — the goroutine worker pool or the
// time-service task — that an Ada environment task would otherwise
// wait for, so a parked goroutine or a live ticker would hang exit.
func (e *emitter) needsProcessExit() bool {
	_, usesTime := e.stdlibImports["time"]
	return e.needsAsyncScheduler || usesTime
}

// needsDeadlockDetection reports whether the main task can block on a
// channel (its own channels, time's timer channels, or sync.Cond's), so
// the generated main opts in to Go's "all goroutines are asleep"
// deadlock report (Scheduler.Set_Deadlock_Detection). Hand-written Ada
// never opts in: it may feed channels from tasks the scheduler cannot
// see.
func (e *emitter) needsDeadlockDetection() bool {
	if e.pkgName != "main" {
		return false
	}
	_, usesTime := e.stdlibImports["time"]
	_, usesSync := e.stdlibImports["sync"]
	return e.needsAsyncScheduler || e.emptySelect || len(e.chanElemOrder) > 0 ||
		len(e.selectorElemOrder) > 0 || usesTime || usesSync
}

// needsMainHandler reports whether Main gets the outer exception
// handler that routes an escaping panic through
// Gada.Core.Process.Unhandled / Unhandled_Panic: Go's "panic: …"
// report and exit status 2, without waiting for runtime tasks. Every
// Go main gets it — without it GNAT's last-chance handler ends the
// program with status 1 (ADR-0011).
func (e *emitter) needsMainHandler() bool {
	return e.pkgName == "main"
}

// emitMainProcedure handles every Go `package main` file without
// interface declarations: it produces `procedure Main is <nested-subs
// + hoisted-decls> begin <main-body> end Main;`. With no nested
// subprograms and no hoisted declarations the layout collapses to the
// tight `procedure Main is begin ... end Main;` form.
func (e *emitter) emitMainProcedure() {
	l := e.gatherMain()
	if e.err != nil {
		return
	}
	e.emitMainProc(l, true)
}

// emitMainUnits handles a `package main` file that declares interface
// types. Ada forbids abstract/dispatching subprograms nested in a
// subprogram body (gnat: "not dispatching (must be defined in a package
// spec)"), so the types and their operations cannot live in
// `procedure Main`'s declarative part. Instead three units are emitted:
//   - main_types.ads — `package Main_Types` spec: type declarations
//     (interfaces + abstract op specs, tagged records + overriding
//     specs), generic instantiations, and plain-function specs.
//   - main_types.adb — package body: the subprogram bodies, plus the
//     reflect-metadata elaboration (a package body has an elaboration
//     part, so registration runs before Main).
//   - main.adb (e.buf) — `with Main_Types; use Main_Types;` +
//     `procedure Main` holding main's own declarations and body.
func (e *emitter) emitMainUnits(withs []string) {
	l := e.gatherMain()
	if e.err != nil {
		return
	}
	const typesPkg = "Main_Types"
	// GNAT file-name rule: unit Main_Types lives in main_types.ads/.adb.
	const specFile = "main_types.ads"
	const bodyFile = "main_types.adb"

	e.emitAux(specFile, withs, func() {
		e.println("package " + typesPkg + " is")
		e.println("")
		e.indent++
		if err := e.emitTypeDecls(); err != nil {
			e.fail(err)
			return
		}
		// Generic instantiations live in the spec so both the body and
		// Main (which withs this unit) can see them.
		needSep := e.fileHasTypeDecls()
		emitGroup := func(has bool, sepBefore *bool, fn func()) {
			if !has {
				return
			}
			if *sepBefore {
				e.println("")
			}
			fn()
			*sepBefore = true
		}
		sep := needSep
		emitGroup(len(e.sliceElemOrder) > 0, &sep, e.emitSliceInstantiations)
		emitGroup(len(e.mapPairOrder) > 0, &sep, e.emitMapInstantiations)
		emitGroup(len(e.chanElemOrder) > 0, &sep, e.emitChannelInstantiations)
		emitGroup(len(e.selectorElemOrder) > 0, &sep, e.emitSelectorInstantiations)
		emitGroup(e.needsCorePanic, &sep, e.emitPanicInstantiation)
		// Plain functions get a spec here; overriding methods already
		// have their overriding specs in the type declarations above.
		// The specs precede the package vars: a var's declaration
		// freezes its type, and a function returning a tagged type is
		// one of its primitives, which Ada requires to be declared
		// before the type is frozen ("declared too late").
		for _, fn := range l.others {
			if fn.Receiver != nil {
				continue
			}
			if sep {
				e.println("")
			}
			spec, ok := e.subpSpec(fn)
			if !ok {
				return
			}
			e.println(spec)
			sep = true
		}
		// Package-level vars live in the spec: visible to the bodies
		// and to Main.
		emitGroup(len(e.globals) > 0, &sep, e.emitGlobalVars)
		e.indent--
		e.println("")
		e.println("end " + typesPkg + ";")
	})

	e.emitAux(bodyFile, withs, func() {
		e.println("package body " + typesPkg + " is")
		e.println("")
		e.indent++
		// JSON marshalers must precede the subprogram bodies that call
		// them: Ada has no forward references within a declarative
		// part, so a Json_Marshal_T emitted after the handler body
		// that references it would not compile.
		if len(e.jsonStructOrder) > 0 {
			e.emitJSONMarshalers()
			e.println("")
		}
		// Goroutine entry points of the go statements in these bodies
		// live at library level, outside any frame (emitGoEntryDecls).
		typesEnts := e.emitGoEntryDecls(e.gosOf(l.others...))
		for i, fn := range l.others {
			if i > 0 {
				e.println("")
			}
			e.emitSubprogram(fn)
		}
		e.emitGoEntryBodies(typesEnts)
		e.indent--
		e.println("")
		e.println("begin")
		e.indent++
		// Register reflect metadata for every defined type in the
		// package elaboration, before Main runs.
		if e.needsReflect {
			meta, err := collectTypeMeta(e.file.Decls)
			if err != nil {
				e.fail(err)
				return
			}
			e.emitTypeMetadata(meta.entries())
			e.emitInterfaceSatisfaction(meta, satisfiedPairs(e.file.Decls))
		}
		e.indent--
		e.println("end " + typesPkg + ";")
	})

	for _, w := range withs {
		e.println(w)
	}
	e.println("with " + typesPkg + ";")
	e.println("use " + typesPkg + ";")
	if len(withs) > 0 {
		e.println("")
	}
	e.emitMainProc(l, false)
}

// emitAux emits one auxiliary compilation unit into e.aux under name,
// starting from a fresh buffer with the file's with-clauses.
func (e *emitter) emitAux(name string, withs []string, fn func()) {
	savedBuf, savedIndent := e.buf, e.indent
	e.buf = &strings.Builder{}
	e.indent = 0
	for _, w := range withs {
		e.println(w)
	}
	e.println("")
	fn()
	e.aux[name] = e.buf.String()
	e.buf, e.indent = savedBuf, savedIndent
}

// emitMainProc emits `procedure Main is … begin … end Main;`. When
// nestedTypes is true (no interface declarations in the file), type
// declarations, generic instantiations, and sibling subprograms are
// nested in Main's declarative part; when false (interface-bearing
// main, handled by emitMainUnits), they live in the Main_Types units
// and only main's own declarations remain here.
func (e *emitter) emitMainProc(l mainLayout, nestedTypes bool) {
	main := l.main
	others := l.others
	mainDecls, mainBody := l.decls, l.body
	mainDefers, mainGos := l.defers, l.gos
	mainDefersInsideWrapper := l.defersInsideWrapper

	hasSlices := len(e.sliceElemOrder) > 0
	hasMaps := len(e.mapPairOrder) > 0
	hasChans := len(e.chanElemOrder) > 0
	hasSelectors := len(e.selectorElemOrder) > 0
	hasPanic := e.needsCorePanic
	hasTypes := nestedTypes && e.fileHasTypeDecls()
	hasInst := nestedTypes && (hasSlices || hasMaps || hasChans || hasSelectors || hasPanic)
	// Main is a panic frame (anyval.go) whenever the program can panic.
	mainFrame := main != nil && hasPanic && e.needsMainHandler()
	mainToken := mainFrame && bodyCallsRecover(main.Body)
	// A head define whose initialiser can fail (a panic or runtime
	// error in a call, an index, a division, ...) must run inside the
	// begin..end Main's crash handler covers, not in Main's
	// declarative part, where an exception escapes the handler (GNAT's
	// exit 1 instead of Go's "panic: ..." and exit 2). Such defines,
	// and the go-statement closures that may name them, move into a
	// block at the head of Main's body.
	wrapDecls := e.needsMainHandler() && declsMayRaise(e, mainDecls)
	// main's deferred calls run in an inner block whose handler already
	// captured a runtime error, so main's handler captures only one
	// raised while those head defines elaborate (Gada_Main_Head).
	headFlag := wrapDecls && mainFrame && mainDefersInsideWrapper
	headDecls, headGos := mainDecls, mainGos
	if wrapDecls {
		mainDecls, mainGos = nil, nil
	}
	hasDeclSection := hasTypes || hasInst || (nestedTypes && (len(others) > 0 || len(e.globals) > 0)) || len(mainDecls) > 0 || (len(mainDefers) > 0 && !mainDefersInsideWrapper) || len(mainGos) > 0 || mainFrame || len(e.gosOf(main)) > 0

	e.println("procedure Main is")
	if hasDeclSection {
		e.println("")
	}

	e.indent++
	if hasTypes {
		if err := e.emitTypeDecls(); err != nil {
			e.fail(err)
			return
		}
	}
	if hasTypes && (hasInst || (nestedTypes && len(others) > 0) || len(mainDecls) > 0 || (len(mainDefers) > 0 && !mainDefersInsideWrapper) || len(mainGos) > 0) {
		e.println("")
	}
	if nestedTypes && hasSlices {
		e.emitSliceInstantiations()
	}
	if nestedTypes && hasSlices && hasMaps {
		e.println("")
	}
	if nestedTypes && hasMaps {
		e.emitMapInstantiations()
	}
	if nestedTypes && (hasSlices || hasMaps) && hasChans {
		e.println("")
	}
	if nestedTypes && hasChans {
		e.emitChannelInstantiations()
	}
	if nestedTypes && (hasSlices || hasMaps || hasChans) && hasSelectors {
		e.println("")
	}
	if nestedTypes && hasSelectors {
		e.emitSelectorInstantiations()
	}
	if nestedTypes && (hasSlices || hasMaps || hasChans || hasSelectors) && hasPanic {
		e.println("")
	}
	if nestedTypes && hasPanic {
		e.emitPanicInstantiation()
	}
	if nestedTypes && (hasSlices || hasMaps || hasChans || hasSelectors || hasPanic) && (len(others) > 0 || len(mainDecls) > 0 || mainFrame) {
		e.println("")
	}
	if len(e.jsonStructOrder) > 0 {
		if nestedTypes && (hasTypes || hasInst || len(others) > 0 ||
			len(mainDecls) > 0) {
			e.println("")
		}
		e.emitJSONMarshalers()
	}
	if nestedTypes && len(e.globals) > 0 {
		// Package-level vars precede the subprograms that use them.
		e.emitGlobalVars()
		e.println("")
	}
	// Goroutine entry points live in Main's own declarative region,
	// never in the spawning function's (emitGoEntryDecls): every go
	// statement of the file in the nested layout, main's own in the
	// interface layout (Main_Types' body holds the others').
	hoistedGos := e.gosOf(main)
	if nestedTypes {
		hoistedGos = e.gosOf(append(append([]*ir.Function{}, others...), main)...)
	}
	hoistedEnts := e.emitGoEntryDecls(hoistedGos)
	if nestedTypes {
		e.emitForwardSpecs(others)
		for i, fn := range others {
			if i > 0 {
				e.println("")
			}
			e.emitSubprogram(fn)
		}
	}
	e.emitGoEntryBodies(hoistedEnts)
	if nestedTypes && len(others) > 0 && len(mainDecls) > 0 {
		e.println("")
	}
	if main != nil {
		// Reset per-main state so leftover queues from a previous
		// subprogram never bleed in (mirrors emitSubprogram).
		e.pendingRecvs = nil
		e.pendingAsserts = nil
		e.pendingHead = nil
		e.deferredDecls = map[string]bool{}
		e.unboundedStrings = map[string]bool{}
		e.curFn = main
		e.populateLocals(main)
		e.headNames = declNames(headDecls)
		e.bodyExit = ""
		e.curPanicFrame = mainFrame
		e.curRecoverToken = mainToken
		if mainFrame && nestedTypes && len(others) > 0 && len(mainDecls) == 0 {
			e.println("")
		}
		e.emitFrameDecls(mainToken, mainFrame)
		if headFlag {
			e.println(mainHeadFlag + " : Boolean := True;")
		}
	}
	for _, a := range mainDecls {
		e.emitVarDecl(a)
	}
	if len(mainDefers) > 0 && !mainDefersInsideWrapper {
		e.emitDeferClosuresAndBlocks(mainDefers)
	}
	if len(mainGos) > 0 {
		e.emitGoSpawnSlot()
	}
	e.indent--

	if hasDeclSection {
		e.println("")
	}

	e.println("begin")
	e.indent++

	// Register reflect metadata for every defined type before any user
	// code runs (a procedure body has no separate elaboration part, so
	// the prologue of Main is the module-init point). In the
	// interface-bearing layout the registration lives in Main_Types'
	// elaboration instead (emitMainUnits), so skip it here.
	if e.needsReflect && nestedTypes {
		meta, err := collectTypeMeta(e.file.Decls)
		if err != nil {
			e.fail(err)
			return
		}
		e.emitTypeMetadata(meta.entries())
		e.emitInterfaceSatisfaction(meta, satisfiedPairs(e.file.Decls))
	}

	// `package main` files that contain *any* go-stmt anywhere — in
	// main itself, in a sibling subprogram, or hoisted into a closure
	// — own the scheduler lifecycle: bring up the worker pool before
	// any user code runs, tear it down after. Keying on the file-wide
	// `e.needsAsyncScheduler` (rather than just main's body) avoids
	// the trap where main has no `go` itself but calls a helper that
	// does — without Init the helper's Spawn would crash with the
	// "Init not called" precondition.
	if e.needsAsyncScheduler {
		e.println("Gada.Async.Scheduler.Init;")
		// A panic nothing recovers in a goroutine ends the program as
		// in main. Without a panic instance the scheduler's default
		// (Gada.Core.Process.Unhandled) already reports runtime errors;
		// with one, its Goroutine_Exit also reports Go panic values and
		// their report chain. 'Unrestricted_Access: the instance may be
		// nested in Main, which never returns while goroutines run (it
		// ends through Gada.Core.Process).
		if e.needsCorePanic {
			e.println("Gada.Async.Scheduler.Set_Unhandled_Handler (" + panicPkg + ".Goroutine_Exit'Unrestricted_Access);")
		}
	}
	if e.needsDeadlockDetection() {
		e.println("Gada.Async.Scheduler.Set_Deadlock_Detection (True);")
	}
	// Package initialisers that call functions run before main's body.
	globalInitsRan := e.emitGlobalInits()

	if wrapDecls {
		e.println("declare")
		e.indent++
		for _, a := range headDecls {
			e.emitVarDecl(a)
		}
		if len(headGos) > 0 {
			e.emitGoSpawnSlot()
		}
		e.indent--
		e.println("begin")
		e.indent++
		if headFlag {
			e.println(mainHeadFlag + " := False;")
		}
	}

	if mainDefersInsideWrapper {
		e.println("declare")
		e.indent++
		e.emitDeferClosuresAndBlocks(mainDefers)
		e.indent--
		e.println("begin")
		e.indent++
	}

	// Drain pending head-of-main `v := <-c` / `v, ok := x.(T)` defines in
	// source order (all receives, then all assertions — same queues and
	// order as emitSubprogram) before any main body statement, matching
	// Go's "RHS evaluates at the := point" semantics.
	emittedAny := e.drainPending() || globalInitsRan
	// A `return` in a main that must end via Exit_Main cannot lower to
	// Ada `return;` — that would leave Main without reaching Exit_Main,
	// and the environment task would then wait on the worker pool /
	// time service forever. Wrap the body in a named loop and lower the
	// return to `exit Go_Main_Body;`, which leaves the defer block
	// normally (defers run) and falls through to Exit_Main.
	mainExitLoop := e.needsProcessExit() && bodyHasReturn(mainBody)
	if mainExitLoop {
		e.println(mainExitLabel + " : loop")
		e.indent++
		e.inMainExitLoop = true
	}
	if e.emitStmtSeq(mainBody) {
		emittedAny = true
	}
	if mainExitLoop {
		e.println("exit " + mainExitLabel + ";")
		e.inMainExitLoop = false
		e.indent--
		e.println("end loop " + mainExitLabel + ";")
	}
	if !emittedAny {
		e.println("null;")
	}

	if mainDefersInsideWrapper {
		e.indent--
		if mainFrame {
			e.emitCaptureHandler()
		} else {
			e.emitFatalHandler()
		}
		e.println("end;")
	}
	if wrapDecls {
		e.indent--
		e.println("end;")
	}

	// Go main-return semantics (ADR-0011): once main's body and its
	// defers complete, the process ends — goroutines still parked or
	// running and pending timers are abandoned, not joined. The
	// scheduler is therefore not Shutdown here (that would join them).
	if e.needsProcessExit() {
		e.println("Gada.Core.Process.Exit_Main;")
	}

	if e.needsMainHandler() {
		// Mirror emitSubprogram's indent dance: body is at N+1; emit
		// `exception` at N and the when-arm contents inside it; the
		// trailing `e.indent--` below brings us to N=0 for `end Main;`.
		e.indent--
		e.println("exception")
		e.indent++
		if mainFrame {
			// Main_Exit reports an unrecovered panic (or a non-panic
			// exception) and ends the process with status 2; when one
			// of main's deferred calls recovered, main returns
			// normally (Go exit 0).
			e.println("when E : others =>")
			e.indent++
			if !mainDefersInsideWrapper {
				// No inner block converted a runtime error yet.
				e.println(panicPkg + ".Capture (E);")
			} else if headFlag {
				// One raised by a head define reached no inner block.
				e.println("if " + mainHeadFlag + " then")
				e.indent++
				e.println(panicPkg + ".Capture (E);")
				e.indent--
				e.println("end if;")
			}
			e.println(panicPkg + ".Main_Exit (E, " + panicBase + ", " + deferPanicked + ");")
			if e.needsProcessExit() {
				e.println("Gada.Core.Process.Exit_Main;")
			}
			e.indent--
		} else {
			// Anything else escaping main (a runtime check) is Go's
			// exit-status-2 crash.
			e.println("when E : others =>")
			e.indent++
			e.println("Gada.Core.Process.Unhandled (E);")
			e.indent--
		}
	}

	e.indent--
	e.println("end Main;")
	e.curPanicFrame = false
	e.curRecoverToken = false
}

// emitPackageBody handles non-main packages: emits `package body P
// is ... end P;` with one sibling subprogram per top-level Go func.
func (e *emitter) emitPackageBody() {
	pkg := adaIdent(e.pkgName)

	// fns holds every subprogram body to emit, in source order: plain
	// top-level functions and (item 5c) the overriding method bodies of
	// interface-deriving tagged types — the bodies completing the specs
	// 5b-ii declared. A method that is not an overriding op (a receiver
	// on a non-deriving type, or a method outside any derived interface)
	// stays reflect-metadata-only; its direct-call emission rides a later
	// item.
	overriding := overridingMethods(e.file.Decls)
	var fns []*ir.Function
	for _, d := range e.file.Decls {
		switch d := d.(type) {
		case *ir.Function:
			if d.Receiver != nil {
				if overriding[d] {
					fns = append(fns, d)
				}
				continue
			}
			fns = append(fns, d)
		}
	}

	var metaEntries []typeMetaEntry
	var metaSet *typeMetaSet
	if e.needsReflect {
		meta, err := collectTypeMeta(e.file.Decls)
		if err != nil {
			e.fail(err)
			return
		}
		metaSet = meta
		metaEntries = meta.entries()
	}

	hasSlices := len(e.sliceElemOrder) > 0
	hasMaps := len(e.mapPairOrder) > 0
	hasChans := len(e.chanElemOrder) > 0
	hasSelectors := len(e.selectorElemOrder) > 0
	hasPanic := e.needsCorePanic
	hasTypes := e.fileHasTypeDecls()

	e.println("package body " + pkg + " is")
	if hasTypes || hasSlices || hasMaps || hasChans || hasSelectors || hasPanic || len(fns) > 0 {
		e.println("")
	}

	e.indent++
	if hasTypes {
		if err := e.emitTypeDecls(); err != nil {
			e.fail(err)
			return
		}
	}
	if hasTypes && (hasSlices || hasMaps || hasChans || hasSelectors || hasPanic) {
		e.println("")
	}
	if hasSlices {
		e.emitSliceInstantiations()
	}
	if hasSlices && hasMaps {
		e.println("")
	}
	if hasMaps {
		e.emitMapInstantiations()
	}
	if (hasSlices || hasMaps) && hasChans {
		e.println("")
	}
	if hasChans {
		e.emitChannelInstantiations()
	}
	if (hasSlices || hasMaps || hasChans) && hasSelectors {
		e.println("")
	}
	if hasSelectors {
		e.emitSelectorInstantiations()
	}
	if (hasSlices || hasMaps || hasChans || hasSelectors) && hasPanic {
		e.println("")
	}
	if hasPanic {
		e.emitPanicInstantiation()
	}
	if (hasTypes || hasSlices || hasMaps || hasChans || hasSelectors || hasPanic || len(e.jsonStructOrder) > 0) && len(fns) > 0 {
		e.println("")
	}
	if len(e.jsonStructOrder) > 0 {
		e.emitJSONMarshalers()
		if len(fns) > 0 {
			e.println("")
		}
	}
	if len(e.globals) > 0 {
		e.emitGlobalVars()
		e.println("")
	}
	// Goroutine entry points live at library level, outside any frame
	// (emitGoEntryDecls).
	pkgEnts := e.emitGoEntryDecls(e.gosOf(fns...))
	e.emitForwardSpecs(fns)
	for i, fn := range fns {
		if i > 0 {
			e.println("")
		}
		e.emitSubprogram(fn)
	}
	e.emitGoEntryBodies(pkgEnts)
	e.indent--

	if hasTypes || hasSlices || hasMaps || hasChans || hasSelectors || len(fns) > 0 {
		e.println("")
	}
	// Module-init: register every defined type's metadata in the
	// package body's elaboration part (runs once, before any caller).
	if len(metaEntries) > 0 || len(e.globalInits) > 0 || len(e.initFuncs()) > 0 {
		e.println("begin")
		e.indent++
		if len(metaEntries) > 0 {
			e.emitTypeMetadata(metaEntries)
			e.emitInterfaceSatisfaction(metaSet, satisfiedPairs(e.file.Decls))
		}
		e.emitGlobalInits()
		e.indent--
	}
	e.println("end " + pkg + ";")
}

// populateLocals walks fn's signature and the leading run of `:=`
// declarations to populate e.localTypes for the subprogram's scope.
// It is called once per subprogram before any body-stmt emit so
// IndexExpr / SliceExpr / slice-typed BuiltinCall emit sites can
// resolve their dispatch by looking up an Ident's declared type.
func (e *emitter) populateLocals(fn *ir.Function) {
	e.localTypes = map[string]ir.Type{}
	for n, t := range e.globalTypes {
		e.localTypes[n] = t
	}
	for n := range e.globalUnbounded {
		e.unboundedStrings[n] = true
	}
	e.seedOuterScope()
	for _, p := range fn.Params {
		if p.Name != "" && p.Type != nil {
			e.localTypes[p.Name] = p.Type
			// A parameter shadows a same-named package string var.
			delete(e.unboundedStrings, p.Name)
		}
	}
	e.recordResults(fn)
	for _, s := range fn.Body {
		a, ok := s.(*ir.Assign)
		if !ok || !a.Define {
			break
		}
		e.recordDefine(a)
	}
}

// prescanDefines records every `:=` nested anywhere in stmts (past the
// head-of-body run populateLocals covers), so the with-clause pre-pass
// sees the flags their declarations will need (Unbounded_String,
// Gada.Std.Errors, …). Emission re-records each one at its declare
// block, in source order.
func (e *emitter) prescanDefines(stmts []ir.Stmt) {
	for _, s := range stmts {
		switch s := s.(type) {
		case *ir.Assign:
			if s.Define {
				e.recordDefine(s)
			}
		case *ir.If:
			if a, ok := s.Init.(*ir.Assign); ok && a.Define {
				e.recordDefine(a)
			}
			e.prescanDefines(s.Then)
			e.prescanDefines(s.Else)
		case *ir.For:
			e.prescanDefines(s.Body)
		case *ir.RangeStmt:
			e.noteRangeNeeds(s)
			e.prescanDefines(s.Body)
		case *ir.TypeSwitch:
			for _, c := range s.Cases {
				e.prescanDefines(c.Body)
			}
		case *ir.SelectStmt:
			for _, c := range s.Cases {
				e.prescanDefines(c.Body)
			}
		}
	}
}

// recordDefine registers the names a `:=` declares in e.localTypes
// (and e.unboundedStrings for strings) so later emit sites can
// dispatch on their types.
func (e *emitter) recordDefine(a *ir.Assign) {
	// Comma-ok assertion `v, ok := x.(T)` (item 6b): v binds the
	// asserted type, ok binds bool.
	if len(a.LHS) == 2 && len(a.RHS) == 1 {
		if ta, ok := a.RHS[0].(*ir.TypeAssert); ok && ta.CommaOK {
			if id, ok := a.LHS[0].(*ir.Ident); ok && ta.Type != nil {
				e.localTypes[id.Name] = ta.Type
				if _, isStr := ta.Type.(*ir.StringType); isStr {
					// An `any` asserted to string binds an
					// Unbounded_String (anyval.go).
					e.needsUnbounded = true
				}
			}
			if id, ok := a.LHS[1].(*ir.Ident); ok {
				e.localTypes[id.Name] = &ir.BoolType{}
			}
			return
		}
	}
	// Multi-value out-call `data, err := os.ReadFile(p)` /
	// `q, r := divmod(a, b)`: each LHS binds the corresponding result
	// type; a redeclared name keeps its variable.
	if c, ok := isMultiCallAssign(a); ok {
		for i, lhs := range a.LHS {
			if isRedeclared(a, i) {
				continue
			}
			e.noteErrorType(c.ResultTypes[i])
			_, isStr := c.ResultTypes[i].(*ir.StringType)
			if isStr {
				// Also for `_`: its Discard_N local is an
				// Unbounded_String too.
				e.needsUnbounded = true
			}
			if id, ok := lhs.(*ir.Ident); ok && id.Name != "_" && c.ResultTypes[i] != nil {
				e.localTypes[id.Name] = c.ResultTypes[i]
				if isStr {
					e.unboundedStrings[id.Name] = true
				}
			}
		}
		return
	}
	if isParallel(a) {
		for _, s := range splitParallel(a) {
			if !isRedeclared(s, 0) {
				e.recordDefine(s)
			}
		}
		return
	}
	if len(a.LHS) != 1 || len(a.RHS) != 1 {
		return
	}
	id, ok := a.LHS[0].(*ir.Ident)
	if !ok {
		return
	}
	// `argc := len(os.Args)` lowers through Gada.Std.Strings.
	if bc, ok := a.RHS[0].(*ir.BuiltinCall); ok && bc.Name == "len" &&
		len(bc.Args) == 1 {
		if sel, ok := bc.Args[0].(*ir.Selector); ok {
			if xid, ok := sel.X.(*ir.Ident); ok && xid.Name == "os" &&
				sel.Sel == "Args" {
				if _, ok := e.stdlibImports["os"]; ok {
					e.needsStdStrings = true
				}
			}
		}
	}
	if t := litIntKind(a); t != nil {
		e.localTypes[id.Name] = t
	} else if t, ok := inferRHSType(a.RHS[0]); ok {
		e.localTypes[id.Name] = t
		e.noteErrorType(t)
	} else if elem, ok := e.indexElemType(a.RHS[0]); ok {
		// `v := s[i]` binds the element type.
		e.localTypes[id.Name] = elem
	} else if t := declaredType(a); t != nil {
		// The RHS shape does not type the name (`s := a + b`,
		// `n := f(x)`): use *types.Info's type. The shape-derived
		// type wins when both exist, because translate pins some
		// stdlib results to the port's Ada type (hmac.New → Hmac,
		// where Go says hash.Hash).
		e.localTypes[id.Name] = t
		e.noteErrorType(t)
	}
	// Local Go string vars are declared as Unbounded_String on
	// the Ada side: a `String` object is bound-constrained by its
	// initializer, so `s := ""` would reject any later non-empty
	// assignment with a length check.
	if t := e.defineType(a); t != nil {
		if _, isStr := t.(*ir.StringType); isStr {
			e.unboundedStrings[id.Name] = true
			e.needsUnbounded = true
		}
	}
}

// declaredType is the *types.Info type of the (first) name a
// single-target assignment declares, or nil when the translator had
// none.
func declaredType(a *ir.Assign) ir.Type {
	if len(a.Types) > 0 {
		return a.Types[0]
	}
	return nil
}

// litIntKind is the declared integer kind of a single-name define
// whose RHS is an integer literal (`x := int64(5)`, `var u uint = 3`):
// the translator folds typed constants to bare literals, so the
// literal alone would read as Go int. nil otherwise.
func litIntKind(a *ir.Assign) ir.Type {
	if len(a.RHS) != 1 {
		return nil
	}
	if l, ok := a.RHS[0].(*ir.Lit); !ok || l.Kind != ir.LitInt {
		return nil
	}
	if it, ok := declaredType(a).(*ir.IntType); ok {
		return it
	}
	return nil
}

// defineType is the IR type of a single-name define's target: what
// the RHS shape implies, else the *types.Info type.
func (e *emitter) defineType(a *ir.Assign) ir.Type {
	if t := litIntKind(a); t != nil {
		return t
	}
	if t := e.rhsIRType(a.RHS[0]); t != nil {
		return t
	}
	return declaredType(a)
}

// indexElemType is the element type of `s[i]` over a slice of known
// type.
func (e *emitter) indexElemType(x ir.Expr) (ir.Type, bool) {
	ix, ok := x.(*ir.IndexExpr)
	if !ok {
		return nil, false
	}
	return e.sliceElemForExpr(ix.X)
}

// noteErrorType records that the emitted Ada names
// Gada.Std.Errors.Error_Access (an error-typed local, out-call result
// or signature), so collectWiths adds `with Gada.Std.Errors;`. Any
// package whose API returns error — strconv, io, bufio, not just
// os/errors — can introduce one.
func (e *emitter) noteErrorType(t ir.Type) {
	if _, ok := t.(*ir.ErrorType); ok {
		e.needsStdErrors = true
	}
}

// inferRHSType returns the IR type of a `:=` RHS when it can be
// determined statically without consulting *types.Info. Phase 2
// handles literals (already covered by inferDeclType) and slice
// composite literals (whose element type is on the node). Other
// cases bow out so populateLocals leaves the var off the map and
// downstream emit will fall back to its existing error path.
func inferRHSType(x ir.Expr) (ir.Type, bool) {
	switch x := x.(type) {
	case *ir.Lit:
		switch x.Kind {
		case ir.LitInt:
			return &ir.IntType{}, true
		case ir.LitString:
			return &ir.StringType{}, true
		case ir.LitBool:
			return &ir.BoolType{}, true
		case ir.LitFloat:
			return &ir.Float64Type{}, true
		}
	case *ir.SliceLit:
		return &ir.SliceType{Elem: x.Elem}, true
	case *ir.MakeSlice:
		return &ir.SliceType{Elem: x.Elem}, true
	case *ir.MapLit:
		return &ir.MapType{Key: x.Key, Value: x.Value}, true
	case *ir.StructLit:
		// `p := Point{...}` binds p to the named struct type.
		return &ir.NamedType{Name: x.TypeName}, true
	case *ir.TypeAssert:
		// `v := x.(T)` (single-value, item 6a) binds v to the asserted
		// type T. The comma-ok form never lands here: populateLocals
		// routes 2-LHS defines to its own arm.
		if !x.CommaOK && x.Type != nil {
			return x.Type, true
		}
	case *ir.Call:
		// Stdlib call in expression position with a single result.
		if len(x.ResultTypes) == 1 && x.ResultTypes[0] != nil {
			return x.ResultTypes[0], true
		}
	case *ir.ZeroVal:
		return x.Type, true
	case *ir.BuiltinCall:
		if x.Name == "recover" {
			return &ir.AnyType{}, true
		}
	}
	return nil, false
}

// emitStdlibOutCallDecl is the declarative-region emit for the 2-LHS
// stdlib out-call define `data, err := os.ReadFile(p)`. It declares
// each LHS with its *types.Info-resolved result type and queues a
// pendingOutCall; emitSubprogram/emitMainProc drain the queue at the
// top of the body, emitting `Gada.Std.OS.Read_File (P, Data, Err);`.
func (e *emitter) emitStdlibOutCallDecl(a *ir.Assign, c *ir.Call) {
	var lhs, post []string
	for i, l := range a.LHS {
		id, ok := l.(*ir.Ident)
		if !ok || c.ResultTypes[i] == nil {
			e.fail(fmt.Errorf("emit: multi-value := targets must be plain identifiers with known result types"))
			return
		}
		if isRedeclared(a, i) {
			// `n, err := f()` with err already declared: the call
			// writes the existing variable — through a temp when
			// passing it directly could alias (`v, ok := f(v)`).
			if !e.outActualAliases(id.Name, e.localTypes[id.Name], c) {
				lhs = append(lhs, adaIdent(id.Name))
				continue
			}
			tp, ok := e.declareTemp("Out", c.ResultTypes[i], "")
			if !ok {
				return
			}
			lhs = append(lhs, adaIdent(tp.goName))
			post = append(post, adaIdent(id.Name)+" := "+adaIdent(tp.goName)+";")
			continue
		}
		typ, err := e.typeName(c.ResultTypes[i])
		if err != nil {
			e.fail(err)
			return
		}
		// The blank identifier still needs an Ada object in its `out`
		// position (`_` is not a legal Ada name): a fresh Discard_N
		// local that nothing else refers to, as Discard_OK is for
		// channel receives.
		name := adaIdent(id.Name)
		blank := id.Name == "_"
		if blank {
			e.discardSeq++
			name = fmt.Sprintf("Gada_Discard_%d", e.discardSeq)
		}
		if rt := c.ResultTypes[i]; rt != nil {
			if _, isStr := rt.(*ir.StringType); isStr {
				typ = "Ada.Strings.Unbounded.Unbounded_String"
				if !blank {
					e.unboundedStrings[id.Name] = true
				}
				e.needsUnbounded = true
				decl := name + " : " + typ +
					` := Ada.Strings.Unbounded.To_Unbounded_String ("")`
				e.println(decl + ";")
				lhs = append(lhs, name)
				continue
			}
		}
		decl := name + " : " + typ
		if init := declInit(c.ResultTypes[i]); init != "" {
			decl += " := " + init
		}
		e.println(decl + ";")
		lhs = append(lhs, name)
	}
	e.pendingHead = append(e.pendingHead,
		pendingHeadInit{outCall: &pendingOutCall{call: c, lhs: lhs, post: post}})
	// Key by the *Go* name — refsDeferred matches on ir.Ident.Name,
	// which is still the un-capitalised Go spelling.
	for _, l := range a.LHS {
		if id, ok := l.(*ir.Ident); ok && id.Name != "_" {
			e.deferredDecls[id.Name] = true
		}
	}
}

// emitIOReadAllBody special-cases Phase 7 `body, err := io.ReadAll(r.Body)`
// (define or plain assign): the http port's Request/Response Body_K
// component is already the whole body as a Byte_Slice, so the read
// lowers to a direct assign plus a nil error — the body is in memory,
// and Gada.Std.IO.Read_All's Reader_Access signature does not apply.
// lhs holds the two Ada-side LHS names. Returns false when c is not
// that shape, leaving the caller to emit the generic out-call.
func (e *emitter) emitIOReadAllBody(c *ir.Call, lhs []string) bool {
	sel, ok := c.Fun.(*ir.Selector)
	if !ok || sel.Sel != "ReadAll" || len(c.Args) != 1 || len(lhs) != 2 {
		return false
	}
	xid, ok := sel.X.(*ir.Ident)
	if !ok || xid.Name != "io" {
		return false
	}
	if _, imported := e.stdlibImports["io"]; !imported {
		return false
	}
	bsel, ok := c.Args[0].(*ir.Selector)
	if !ok || bsel.Sel != "Body" {
		return false
	}
	bid, ok := bsel.X.(*ir.Ident)
	if !ok {
		return false
	}
	pt, ok := e.localTypes[bid.Name].(*ir.PointerType)
	if !ok {
		return false
	}
	nt, ok := pt.Elem.(*ir.NamedType)
	if !ok || (nt.Name != "Request" && nt.Name != "Response") {
		return false
	}
	e.needsStdErrors = true
	e.println(lhs[0] + " := " + e.emitExpr(c.Args[0]) + ";")
	e.println(lhs[1] + " := Gada.Std.Errors.No_Error;")
	return true
}

// emitPendingHead drains the pendingHead queue in source order: each
// 2-LHS out-call define becomes its `Pkg.Member (args…, L1, L2);`
// statement, each deferred `v := rhs` becomes `V := Rhs;` at the top
// of the body — preserving Go's "RHS evaluates at the := point" order
// that Ada declarative initialisers cannot honour for out-call results.
func (e *emitter) emitPendingHead() {
	for _, ph := range e.pendingHead {
		if ph.outCall != nil {
			po := ph.outCall
			if e.emitIOReadAllBody(po.call, po.lhs) {
				continue
			}
			e.emitOutCallStmt(po.call, po.lhs)
			for _, p := range po.post {
				e.println(p)
			}
		} else {
			rhs := e.emitExpr(ph.rhs)
			if e.unboundedStrings[ph.name] {
				rhs = "Ada.Strings.Unbounded.To_Unbounded_String (" + rhs + ")"
			}
			e.println(ph.lhs + " := " + rhs + ";")
		}
	}
	e.pendingHead = nil
}

// refsDeferred reports whether x mentions any name whose decl
// initialiser was deferred to the body (out-call targets and their
// transitive dependents), so the caller can defer this init too.
func (e *emitter) refsDeferred(x ir.Expr) bool {
	switch x := x.(type) {
	case nil:
		return false
	case *ir.Ident:
		return e.deferredDecls[x.Name]
	case *ir.Lit:
		return false
	case *ir.BinOp:
		return e.refsDeferred(x.X) || e.refsDeferred(x.Y)
	case *ir.UnaryOp:
		return e.refsDeferred(x.X)
	case *ir.Convert:
		return e.refsDeferred(x.X)
	case *ir.Selector:
		return e.refsDeferred(x.X)
	case *ir.SliceLit:
		for _, el := range x.Elems {
			if e.refsDeferred(el) {
				return true
			}
		}
		return false
	case *ir.MapLit:
		for _, en := range x.Entries {
			if e.refsDeferred(en.Key) || e.refsDeferred(en.Value) {
				return true
			}
		}
		return false
	case *ir.StructLit:
		for _, fv := range x.Fields {
			if e.refsDeferred(fv.Value) {
				return true
			}
		}
		return false
	case *ir.MakeChan:
		return e.refsDeferred(x.Capacity)
	case *ir.MakeSlice:
		return e.refsDeferred(x.Len)
	case *ir.TypeAssert:
		return e.refsDeferred(x.X)
	case *ir.IndexExpr:
		return e.refsDeferred(x.X) || e.refsDeferred(x.Index)
	case *ir.SliceExpr:
		return e.refsDeferred(x.X) || e.refsDeferred(x.Low) || e.refsDeferred(x.High)
	case *ir.BuiltinCall:
		for _, a := range x.Args {
			if e.refsDeferred(a) {
				return true
			}
		}
		return false
	case *ir.Call:
		if e.refsDeferred(x.Fun) {
			return true
		}
		for _, a := range x.Args {
			if e.refsDeferred(a) {
				return true
			}
		}
		return false
	case *ir.ChanRecv:
		return e.refsDeferred(x.Chan)
	}
	return false
}

// emitSubprogram writes one function or procedure body, with its
// hoisted declarations and statement body.
//
// Phase 2 lift: defer sites in fn.Body get pulled out and emitted in
// the declarative region as one nested closure procedure plus one
// `Defer_Block (Op => Closure'Access)` per site. Ada finalises the
// declared blocks in reverse-of-declaration order at scope exit
// *including under exception unwind*, so the emit gets Go's LIFO
// `defer`-during-panic semantics with no defer-chain bookkeeping
// at runtime.
//
// If the function calls panic or recover, or has defers in a program
// that can panic (a deferred callee may recover), the body is wrapped in
// `begin … exception when Panicking => …; end;` per ADR-0007's
// per-function panic-recover wrapper contract. The handler re-raises
// iff `Is_Panicking` is still True, matching Go's "if no deferred
// call recovered, the panic propagates" rule.
func (e *emitter) emitSubprogram(fn *ir.Function) {
	if e.err != nil {
		return
	}
	// Reset per-subprogram state before populateLocals so leftover
	// pending receives/assertions from a previous subprogram never
	// bleed in.
	e.pendingRecvs = nil
	e.pendingAsserts = nil
	e.pendingHead = nil
	e.deferredDecls = map[string]bool{}
	e.unboundedStrings = map[string]bool{}
	stop := func(a *ir.Assign) bool {
		return mentionsAny(a.RHS, namedResultSet(fn))
	}
	fn = hoistDeferCaptures(fn, stop)
	e.curFn = fn
	e.populateLocals(fn)
	header, name, ok := e.subpHeader(fn)
	if !ok {
		return
	}
	e.println(header)

	// A head define reading a named result must run after the result
	// is zeroed at the top of the body, not in the declarative part.
	decls, body := splitDecls(fn.Body, stop)
	e.headNames = declNames(decls)
	defers := collectDefers(fn.Body)
	gos := collectGoStmts(fn.Body)
	// A function with defers is a panic frame (anyval.go) whenever the
	// program can panic at all, not only when its own body says
	// panic/recover: a deferred callee may recover a panic raised
	// further down, and the function must then return normally instead
	// of re-raising. A function without defers cannot recover anything,
	// so a panic simply propagates through it.
	usesPanic := len(defers) > 0 && e.needsCorePanic
	e.curPanicFrame = usesPanic
	e.curRecoverToken = e.needsCorePanic && bodyCallsRecover(fn.Body)
	// A deferred `x.M()` arms the token by method name alone (the
	// concrete method behind an interface is unknown statically), so
	// every method named like one that recovers takes the token too,
	// recover() or not: otherwise a helper it calls could take it.
	takesToken := e.curRecoverToken ||
		(e.needsCorePanic && fn.Receiver != nil && e.recoverMethods[fn.Name])

	// When the function uses both `defer` and `panic`/`recover`, the
	// Defer_Block declarations must live *inside* the begin..end the
	// exception handler wraps — otherwise the handler would re-raise
	// before the deferred call had a chance to call `recover()`. Ada's
	// finalisation runs as the inner block is left, *before* the
	// enclosing handler matches; `recover()` pops the panic and the
	// handler sees `Is_Panicking = False` so it swallows.
	defersInsideWrapper := len(defers) > 0 && usesPanic

	// A single named result is an Ada function local returned by
	// value, so a `return` inside the deferred calls' scope would fix
	// the value before they run, and a deferred literal assigning the
	// result would be lost. The body and the Defer_Blocks then run in
	// a block inside a loop that a Go `return` leaves (after storing
	// its operand in the result), and the function returns the result
	// as it stands once the deferred calls ran.
	if len(defers) > 0 && len(fn.Results) == 1 && !isMultiResult(fn) && hasNamedResults(fn) {
		e.discardSeq++
		e.bodyExit = adaIdent(hiddenGo("Body", e.discardSeq))
		defersInsideWrapper = true
	} else {
		e.bodyExit = ""
	}
	bodyExit := e.bodyExit

	// --- declarative region ---
	e.indent++
	// The recover token must be taken before anything else runs.
	e.emitFrameDecls(takesToken, usesPanic)
	if takesToken && !e.curRecoverToken {
		e.println("pragma Unreferenced (" + recoverArm + ");")
	}
	if usesPanic {
		e.emitResultSlotDecl(fn)
	}
	e.emitNamedSingleResultDecl(fn)
	e.emitResultAliasDecls(fn)
	for _, a := range decls {
		e.emitVarDecl(a)
	}
	if len(defers) > 0 && !defersInsideWrapper {
		e.emitDeferClosuresAndBlocks(defers)
	}
	if len(gos) > 0 {
		e.emitGoSpawnSlot()
	}
	e.indent--

	// --- body ---
	e.println("begin")
	e.indent++ // body level

	// When defers and panic/recover combine, an inner declare scope
	// puts Defer_Block declarations *outside* the inner begin..end,
	// so they finalise as the inner block is left during unwind. The
	// function-level exception handler then sees `Is_Panicking = False`
	// (because the deferred call's `recover()` popped the panic during
	// finalisation) and swallows. Without this layering, the handler
	// would re-raise before defers had a chance to recover.
	if bodyExit != "" {
		e.println(bodyExit + " : loop")
		e.indent++
	}
	if defersInsideWrapper {
		e.println("declare")
		e.indent++
		e.emitDeferClosuresAndBlocks(defers)
		e.indent--
		e.println("begin")
		e.indent++
	}

	// Drain pending `v := <-c` receives in source order. Each lowers
	// to a `declare Discard_OK : Boolean; begin
	// Channels_Of_T.Receive (C, V, Discard_OK); end;` block. The
	// receive happens before any subsequent body statement so Go's
	// "RHS evaluates at the := point" semantics hold; the inner
	// declare scope keeps Discard_OK from colliding across multiple
	// receive sites and from leaking into the surrounding scope.
	// Drain deferred head-of-body initialisers (stdlib out-calls and
	// their dependents) first, in source order, then the receives,
	// then the comma-ok type assertions (each lowers to `OK := X in
	// T'Class; if OK then V := T (X); end if;`), so every later body
	// statement sees Go's at-the-:= values.
	emittedAny := e.emitResultZeroInits(fn)
	if e.drainPending() {
		emittedAny = true
	}
	if e.emitStmtSeq(body) {
		emittedAny = true
	}
	if !emittedAny {
		// Ada requires at least one statement between `begin` and
		// `end`. DeferStmt is silent at emit time (hoisted), so a
		// function whose only statements are defers also lands here.
		e.println("null;")
	}
	if len(fn.Results) == 1 && e.needsCorePanic && !bodyHasReturn(fn.Body) && bodyExit == "" {
		// A Go function may end in panic(...) with no return; an Ada
		// function body needs one (never reached).
		e.println("return " + e.resultValue(fn) + ";")
	}

	if defersInsideWrapper {
		// Close the inner declare's begin..end so its Defer_Blocks
		// finalise before the function-level handler matches.
		e.indent--
		if usesPanic {
			e.emitCaptureHandler()
		} else if e.needsMainHandler() {
			// The Defer_Blocks are finalised as this block is left,
			// after its handler: Go's fatal error runs none of them.
			e.emitFatalHandler()
		}
		e.println("end;")
	}
	if bodyExit != "" {
		e.println("exit " + bodyExit + ";")
		e.indent--
		e.println("end loop " + bodyExit + ";")
		e.println("return " + e.resultValue(fn) + ";")
	}

	if len(defers) > 0 && !usesPanic && e.needsMainHandler() && bodyExit == "" {
		// Without the panic protocol a stack overflow would still run
		// the deferred calls as it unwinds: Go's fatal error runs none.
		// The body's handler runs before the declarative part (and its
		// Defer_Blocks) is finalised.
		e.indent--
		e.emitFatalHandler()
		e.indent++
	}

	if usesPanic {
		// Function-level exception handler at one less indent than the
		// body, paired with the function's `begin`. The body is at
		// indent N+1 right now; emit `exception` at N, then everything
		// inside it at N+1 / N+2 / N+3, returning to N+1 at the end so
		// the final `e.indent--` lines up `end f;` with `begin`.
		e.indent--
		e.println("exception")
		e.indent++
		e.println("when E : others =>")
		e.indent++
		// Propagates an unrecovered panic, re-raises a non-panic
		// exception, and returns when a deferred call recovered.
		e.println(panicPkg + ".Settle (E, " + panicBase + ", " + deferPanicked + ");")
		if len(fn.Results) == 1 {
			// A recovered panic returns the named result's current
			// value, else the zero value; a multi-result procedure's
			// out parameters already hold theirs.
			e.println("return " + e.resultValue(fn) + ";")
		} else if isMultiResult(fn) && !hasNamedResults(fn) {
			// Unnamed results are out parameters that `return a,
			// boom()` may have half-assigned before the panic; Go
			// returns zeros for every unnamed result after a recover
			// — unless the return completed and a deferred call
			// panicked afterwards: the results then stay as returned.
			e.println("if not " + resultReturned + " then")
			e.indent++
			for i := range fn.Results {
				out := e.emitExpr(&ir.Ident{Name: resultGoName(fn, i)})
				e.println(out + " := " + zeroLiteralOf(fn.Results[i].Type) + ";")
			}
			e.indent--
			e.println("end if;")
		}
		e.indent--
	}

	e.indent--
	e.println("end " + name + ";")
	e.curPanicFrame = false
	e.curRecoverToken = false
}

// resultValue is the value a single-result function returns when it
// does not reach a Go return (a recovered panic): its named result's
// current value, else the zero value.
func (e *emitter) resultValue(fn *ir.Function) string {
	if hasNamedResults(fn) {
		return e.emitExpr(&ir.Ident{Name: fn.Results[0].Name})
	}
	if e.curPanicFrame {
		// The value a completed `return` stored (anyval.go).
		if _, isStr := fn.Results[0].Type.(*ir.StringType); isStr {
			return "Ada.Strings.Unbounded.To_String (" + resultSlot + ")"
		}
		return resultSlot
	}
	return zeroLiteralOf(fn.Results[0].Type)
}

// emitDeferClosuresAndBlocks writes the closure procedures + matching
// Defer_Block declarations for `defers` in source order, at the
// current indent. Used in two places: the function declarative region
// (no-panic case) and the inner declare scope (defer + panic case).
func (e *emitter) emitDeferClosuresAndBlocks(defers []*ir.DeferStmt) {
	var body []ir.Stmt
	if e.curFn != nil {
		body = e.curFn.Body
	}
	inLoop := loopDefers(body)
	for i, d := range defers {
		if inLoop[d] {
			e.fail(fmt.Errorf("emit: defer inside a loop is not supported yet: each iteration must push its own deferred call, which needs the closure representation (roadmap/09-language-completeness.md, closures item; docs/imperfections.md)"))
			return
		}
		e.emitDeferSite(i+1, d)
	}
	for i := range defers {
		n := i + 1
		// 'Unrestricted_Access (GNAT extension) bypasses Ada's
		// "subprogram must not be deeper than access type" check. The
		// closure is guaranteed to outlive the Defer_Block (both live
		// in the same declarative region; the block's Finalize fires
		// *before* the closure goes out of scope).
		e.println(fmt.Sprintf("Gada_Defer_%d : Gada.Core.Defer.Defer_Block (Op => Gada_Defer_Closure_%d'Unrestricted_Access);", n, n))
	}
}

// collectDefers returns every DeferStmt under body in source order
// (depth-first; nested defers inside if / for / range bodies are
// hoisted to the enclosing function — Go semantics: defer is bound
// to the *function* scope, not the lexical block).
func collectDefers(body []ir.Stmt) []*ir.DeferStmt {
	var out []*ir.DeferStmt
	var walk func([]ir.Stmt)
	walk = func(ss []ir.Stmt) {
		for _, s := range ss {
			switch s := s.(type) {
			case *ir.DeferStmt:
				out = append(out, s)
			case *ir.If:
				walk(s.Then)
				walk(s.Else)
			case *ir.For:
				walk(s.Body)
			case *ir.RangeStmt:
				walk(s.Body)
			case *ir.TypeSwitch:
				for _, c := range s.Cases {
					walk(c.Body)
				}
			case *ir.SelectStmt:
				for _, c := range s.Cases {
					walk(c.Body)
				}
			}
		}
	}
	walk(body)
	return out
}

// collectGoStmts returns every GoStmt under body in source order
// (depth-first preorder, matching emitStmt's natural traversal). The
// resulting list is used both to emit nested `Go_Closure_<N>` procs
// in the enclosing function's declarative region and to resolve the
// 1-based index that the inline `Spawn (Go_Closure_<N>'…)` call
// emitted at the original source site refers to.
func collectGoStmts(body []ir.Stmt) []*ir.GoStmt {
	var out []*ir.GoStmt
	var walk func([]ir.Stmt)
	walk = func(ss []ir.Stmt) {
		for _, s := range ss {
			switch s := s.(type) {
			case *ir.GoStmt:
				out = append(out, s)
			case *ir.If:
				walk(s.Then)
				walk(s.Else)
			case *ir.For:
				walk(s.Body)
			case *ir.RangeStmt:
				walk(s.Body)
			case *ir.TypeSwitch:
				for _, c := range s.Cases {
					walk(c.Body)
				}
			}
		}
	}
	walk(body)
	return out
}

// mainExitLabel names the loop that wraps main's body when a `return`
// in main must still reach Gada.Core.Process.Exit_Main (ADR-0011).
const mainExitLabel = "Go_Main_Body"

// bodyHasReturn reports whether body contains a return statement at
// any nesting depth of main's own control flow (if/for/range/select/
// type-switch arms). Closures are separate subprograms and not walked.
func bodyHasReturn(body []ir.Stmt) bool {
	for _, s := range body {
		switch s := s.(type) {
		case *ir.Return:
			return true
		case *ir.If:
			if bodyHasReturn(s.Then) || bodyHasReturn(s.Else) {
				return true
			}
		case *ir.For:
			if bodyHasReturn(s.Body) {
				return true
			}
		case *ir.RangeStmt:
			if bodyHasReturn(s.Body) {
				return true
			}
		case *ir.SelectStmt:
			for _, c := range s.Cases {
				if bodyHasReturn(c.Body) {
					return true
				}
			}
		case *ir.TypeSwitch:
			for _, c := range s.Cases {
				if bodyHasReturn(c.Body) {
					return true
				}
			}
		}
	}
	return false
}

// bodyUsesPanicOrRecover walks body for any panic/recover BuiltinCall.
// Per-function flag drives whether the body needs the per-function
// panic-recover wrapper.
func bodyUsesPanicOrRecover(body []ir.Stmt) bool {
	return bodyHasBuiltin(body, func(n string) bool { return n == "panic" || n == "recover" })
}

// bodyCallsRecover reports whether body calls recover() itself (so the
// function takes Go's recover token on entry; Gada.Core.Panic).
func bodyCallsRecover(body []ir.Stmt) bool {
	return bodyHasBuiltin(body, func(n string) bool { return n == "recover" })
}

// bodyHasBuiltin walks body (not into called functions) for a
// BuiltinCall whose name satisfies match.
func bodyHasBuiltin(body []ir.Stmt, match func(string) bool) bool {
	var found bool
	var walkExpr func(ir.Expr)
	var walkStmt func(ir.Stmt)
	walkExpr = func(x ir.Expr) {
		if found || x == nil {
			return
		}
		switch x := x.(type) {
		case *ir.BuiltinCall:
			if match(x.Name) {
				found = true
				return
			}
			for _, a := range x.Args {
				walkExpr(a)
			}
		case *ir.Call:
			walkExpr(x.Fun)
			for _, a := range x.Args {
				walkExpr(a)
			}
		case *ir.TypeAssert:
			walkExpr(x.X)
		case *ir.StructLit:
			for _, f := range x.Fields {
				walkExpr(f.Value)
			}
		case *ir.BinOp:
			walkExpr(x.X)
			walkExpr(x.Y)
		case *ir.UnaryOp:
			walkExpr(x.X)
		case *ir.Convert:
			walkExpr(x.X)
		case *ir.IndexExpr:
			walkExpr(x.X)
			walkExpr(x.Index)
		case *ir.SliceExpr:
			walkExpr(x.X)
			walkExpr(x.Low)
			walkExpr(x.High)
		case *ir.SliceLit:
			for _, e := range x.Elems {
				walkExpr(e)
			}
		case *ir.MapLit:
			for _, ent := range x.Entries {
				walkExpr(ent.Key)
				walkExpr(ent.Value)
			}
		case *ir.Selector:
			walkExpr(x.X)
		}
	}
	walkStmt = func(s ir.Stmt) {
		if found || s == nil {
			return
		}
		switch s := s.(type) {
		case *ir.BuiltinCall:
			if match(s.Name) {
				found = true
				return
			}
			for _, a := range s.Args {
				walkExpr(a)
			}
		case *ir.Assign:
			for _, x := range s.LHS {
				walkExpr(x)
			}
			for _, x := range s.RHS {
				walkExpr(x)
			}
		case *ir.If:
			walkStmt(s.Init)
			walkExpr(s.Cond)
			for _, t := range s.Then {
				walkStmt(t)
			}
			for _, t := range s.Else {
				walkStmt(t)
			}
		case *ir.For:
			walkStmt(s.Init)
			walkExpr(s.Cond)
			walkStmt(s.Post)
			for _, t := range s.Body {
				walkStmt(t)
			}
		case *ir.Return:
			for _, x := range s.Results {
				walkExpr(x)
			}
		case *ir.Call:
			walkExpr(s.Fun)
			for _, x := range s.Args {
				walkExpr(x)
			}
		case *ir.ExprStmt:
			walkExpr(s.X)
		case *ir.RangeStmt:
			walkExpr(s.X)
			for _, t := range s.Body {
				walkStmt(t)
			}
		case *ir.TypeSwitch:
			walkExpr(s.X)
			for _, c := range s.Cases {
				for _, t := range c.Body {
					walkStmt(t)
				}
			}
		case *ir.DeferStmt:
			walkStmt(s.Call)
		case *ir.SelectStmt:
			for _, c := range s.Cases {
				walkExpr(c.Value)
				for _, t := range c.Body {
					walkStmt(t)
				}
			}
		case *ir.GoStmt:
			walkStmt(s.Call)
		case *ir.ChanSend:
			walkExpr(s.Value)
		}
	}
	for _, s := range body {
		walkStmt(s)
		if found {
			return true
		}
	}
	return false
}

// Goroutine spawn scaffolding (`go f(…)`).
//
// Every go statement gets an entry point the scheduler runs on a fresh
// coroutine: `Gada_Go_Closure_<n>` for `go f()`, or `Gada_Go_Worker_<n>`
// plus a heap-snapshotted argument record for `go f(a, b, …)`. The
// scheduler receives the entry point as an access value, so the entry
// point must not be a subprogram nested in a frame that can end before
// the goroutine runs: GNAT represents an access to a nested subprogram
// by a descriptor (static link + code address; a trampoline on targets
// without descriptors) stored in the frame of the subprogram's parent.
// Once that frame returns, the descriptor is overwritten and the
// scheduler's indirect call jumps through garbage — on x86-64 Linux a
// SIGSEGV ("runtime: out of memory" / STORAGE_ERROR s-intman.adb) when
// a helper `func start(c chan int) { go worker(c) }` or an immediately
// called literal `func() { go worker(c) }()` returns before the
// goroutine is scheduled (ADR-0013 forbids exactly this access).
//
// So the scaffolding is hoisted to the outermost declarative region of
// the compilation unit that holds the go statement, never into the
// function containing it:
//
//   - a library-level package body (Main_Types in the interface layout,
//     a non-main package's body): no static link at all;
//   - `procedure Main` (the nested layout, and main's own go statements
//     in the interface layout): Main's frame lives until the program
//     ends — Main never returns while goroutines run, it leaves through
//     Gada.Core.Process — the same reasoning as the panic instance's
//     Goroutine_Exit'Unrestricted_Access.
//
// This is sound because the scaffolding reads nothing of the spawning
// frame: the callee must be a top-level function (or a standard-library
// function, or an argument-less builtin) and the arguments are evaluated
// at the spawn site and passed by value to Gada_Allocate_Closure_<n>.
// A go statement whose callee would need the spawning frame (a method
// value's receiver, a function-typed variable) is rejected at compile
// time; it needs the closure objects of the "escaping closures" item.
//
// The declarations (types and subprogram specs) are emitted before the
// unit's subprogram bodies, so every spawn site can name them, and the
// bodies after them, so every callee is already declared.

// goEntry is the resolved shape of one go statement's entry point.
type goEntry struct {
	n      int
	args   bool     // `go f(a, …)`: argument capture through a heap record
	callee string   // Ada name of f (argument-capture form)
	names  []string // record components / worker locals, one per parameter
	types  []string // their Ada types
	call   ir.Stmt  // `go f()`: the call Gada_Go_Closure_<n> makes
}

// gosOf returns the go statements, in goIndex order, whose enclosing
// top-level function is one of fns (go statements inside function
// literals count for the literal's enclosing function).
func (e *emitter) gosOf(fns ...*ir.Function) []*ir.GoStmt {
	in := map[*ir.Function]bool{}
	for _, fn := range fns {
		if fn != nil {
			in[fn] = true
		}
	}
	var out []*ir.GoStmt
	for _, g := range e.goOrder {
		if in[e.goOwner[g]] {
			out = append(out, g)
		}
	}
	return out
}

// emitGoSpawnSlot declares the Goroutine_Id slot the inline Spawn
// assignments of a subprogram's go statements target. Spawn returns a
// handle; for fire-and-forget goroutines it is consumed by Shutdown's
// reaper. A plain object, so it may live in the spawning frame.
func (e *emitter) emitGoSpawnSlot() {
	e.println("Gada_Unused_G : Gada.Async.Scheduler.Goroutine_Id;")
}

// goCallArgCount returns the positional-argument count of a go-stmt's
// call, across both the user-function (*ir.Call) and builtin
// (*ir.BuiltinCall) shapes. Zero selects the no-arg closure lowering;
// non-zero selects argument capture.
func goCallArgCount(g *ir.GoStmt) int {
	switch c := g.Call.(type) {
	case *ir.Call:
		return len(c.Args)
	case *ir.BuiltinCall:
		return len(c.Args)
	}
	return 0
}

// goCalleeText renders a go statement's callee for diagnostics.
func goCalleeText(x ir.Expr) string {
	switch x := x.(type) {
	case *ir.Ident:
		return x.Name
	case *ir.Selector:
		return goCalleeText(x.X) + "." + x.Sel
	}
	return "a " + x.NodeKind() + " expression"
}

// topLevelFunc returns the plain (receiver-less) top-level function
// named name, if any.
func (e *emitter) topLevelFunc(name string) (*ir.Function, bool) {
	fn, ok := e.funcByName[name]
	if !ok || fn.Receiver != nil {
		return nil, false
	}
	return fn, true
}

// goEntryOf resolves g's entry point, or fails with a diagnostic when
// the callee cannot be reached from the outermost declarative region.
func (e *emitter) goEntryOf(g *ir.GoStmt) (goEntry, bool) {
	ent := goEntry{n: e.goIndex[g]}
	if goCallArgCount(g) == 0 {
		switch c := g.Call.(type) {
		case *ir.BuiltinCall:
			ent.call = c
			return ent, true
		case *ir.Call:
			switch f := c.Fun.(type) {
			case *ir.Ident:
				// A package-level function (possibly declared in another
				// file of the package); a package-level variable of
				// function type would be a function value. Locals are
				// checked at the spawn site, where they are in scope.
				if _, isVar := e.globalTypes[f.Name]; !isVar {
					ent.call = c
					return ent, true
				}
			case *ir.Selector:
				if id, ok := f.X.(*ir.Ident); ok {
					if _, std := e.stdlibImports[id.Name]; std {
						ent.call = c
						return ent, true
					}
				}
			}
			e.fail(e.goCalleeError(c.Fun))
			return ent, false
		default:
			e.fail(fmt.Errorf("emit: go holds unexpected stmt %T", g.Call))
			return ent, false
		}
	}
	call, ok := g.Call.(*ir.Call)
	if !ok {
		e.fail(fmt.Errorf("emit: go-statement argument capture supports only direct user-function calls; got %T (a builtin with arguments cannot be a goroutine entry point)", g.Call))
		return ent, false
	}
	ident, ok := call.Fun.(*ir.Ident)
	if !ok {
		e.fail(e.goCalleeError(call.Fun))
		return ent, false
	}
	fn, ok := e.topLevelFunc(ident.Name)
	if !ok {
		e.fail(fmt.Errorf("emit: go %s(...) — no top-level function %q in this file to capture arguments for", ident.Name, ident.Name))
		return ent, false
	}
	if len(call.Args) != len(fn.Params) {
		e.fail(fmt.Errorf("emit: go %s(...) passes %d argument(s) but %s declares %d parameter(s)", ident.Name, len(call.Args), ident.Name, len(fn.Params)))
		return ent, false
	}
	ent.args = true
	ent.callee = adaIdent(ident.Name)
	ent.names = make([]string, len(fn.Params))
	ent.types = make([]string, len(fn.Params))
	for i, p := range fn.Params {
		t, err := e.typeName(p.Type)
		if err != nil {
			e.fail(err)
			return ent, false
		}
		if p.Name == "" {
			// Unnamed Go parameter (`func f(int)`): synthesize a stable
			// component name so the record/aggregate/call stay valid Ada
			// rather than emitting an empty identifier. Positional at the
			// spawn site, so the synthetic name is never user-visible.
			ent.names[i] = fmt.Sprintf("Gada_Anon_%d", i+1)
		} else {
			ent.names[i] = adaIdent(p.Name)
		}
		ent.types[i] = t
	}
	return ent, true
}

func (e *emitter) goCalleeError(fun ir.Expr) error {
	return fmt.Errorf("emit: `go %s(…)`: a goroutine's callee must be a top-level function or a standard-library function; a method value or function value as a goroutine entry point needs the spawning frame after it may have returned, which needs closure objects (roadmap/09-language-completeness.md, \"Escaping closures as GC-allocated closure objects\")", goCalleeText(fun))
}

// emitGoEntryDecls writes, at the current (outermost) declarative
// region, the types and subprogram specs of gos' entry points, and
// returns the resolved entries for emitGoEntryBodies (none once a go
// statement is rejected).
func (e *emitter) emitGoEntryDecls(gos []*ir.GoStmt) []goEntry {
	var ents []goEntry
	for _, g := range gos {
		ent, ok := e.goEntryOf(g)
		if !ok {
			return nil
		}
		ents = append(ents, ent)
	}
	for _, ent := range ents {
		if !ent.args {
			e.println(fmt.Sprintf("procedure Gada_Go_Closure_%d;", ent.n))
			continue
		}
		n := ent.n
		rec := fmt.Sprintf("Gada_Go_Closure_%d", n)
		acc := rec + "_Access"
		e.println(fmt.Sprintf("type %s is record", rec))
		e.indent++
		for i := range ent.names {
			e.println(fmt.Sprintf("%s : %s;", ent.names[i], ent.types[i]))
		}
		e.indent--
		e.println("end record;")
		e.println(fmt.Sprintf(
			"type %s is access %s with Storage_Pool => Gada.Core.Memory.Pools.Scanned;",
			acc, rec))
		e.println(fmt.Sprintf(
			"function %s_From_Address is new Ada.Unchecked_Conversion (System.Address, %s);",
			rec, acc))
		e.println(fmt.Sprintf(
			"function Gada_Closure_Addr_%d is new Ada.Unchecked_Conversion (%s, System.Address);",
			n, acc))
		e.println(fmt.Sprintf(
			"procedure %s_Free is new Ada.Unchecked_Deallocation (%s, %s);",
			rec, rec, acc))
		e.println(fmt.Sprintf(
			"function Gada_Allocate_Closure_%d (%s) return System.Address;",
			n, strings.Join(goParams(ent), "; ")))
		e.println(fmt.Sprintf("procedure Gada_Go_Worker_%d;", n))
	}
	if len(ents) > 0 {
		e.println("")
	}
	return ents
}

func goParams(ent goEntry) []string {
	params := make([]string, len(ent.names))
	for i := range ent.names {
		params[i] = ent.names[i] + " : " + ent.types[i]
	}
	return params
}

// emitGoEntryBodies writes the bodies completing emitGoEntryDecls'
// specs. `go f(a, b, …)` keeps Go's snapshot semantics: the arguments
// are evaluated at the spawn site into Gada_Allocate_Closure_<n>, which
// copies them into a fresh record in the collector's scanned pool
// (Gada.Core.Memory.Pools.Scanned), so collected memory the arguments
// reference stays alive until the goroutine starts; Gada_Go_Worker_<n> reads the
// record back via Closure (Current), copies each field into a
// like-named local, frees the block (dead once unpacked — no per-spawn
// leak), then calls f. One record per call site, deliberately not
// deduplicated by signature.
func (e *emitter) emitGoEntryBodies(ents []goEntry) {
	// The bodies read nothing of any function's frame; emit them with
	// package-level visibility only.
	saved := e.saveFrame()
	defer e.restoreFrame(saved)
	e.pendingRecvs, e.pendingAsserts, e.pendingHead = nil, nil, nil
	e.deferredDecls = map[string]bool{}
	e.unboundedStrings = copyBools(e.globalUnbounded)
	e.localTypes = copyTypes(e.globalTypes)
	e.curFn, e.curPanicFrame, e.curRecoverToken = nil, false, false
	e.loopStack, e.inMainExitLoop, e.headNames = nil, false, nil
	e.bodyExit, e.resultAlias = "", nil
	if len(ents) > 0 {
		e.println("")
	}
	for _, ent := range ents {
		n := ent.n
		if !ent.args {
			e.println(fmt.Sprintf("procedure Gada_Go_Closure_%d is", n))
			e.println("begin")
			e.indent++
			switch c := ent.call.(type) {
			case *ir.Call:
				e.emitCallStmt(c)
			case *ir.BuiltinCall:
				e.emitBuiltinStmt(c)
			}
			e.indent--
			e.println(fmt.Sprintf("end Gada_Go_Closure_%d;", n))
			continue
		}
		rec := fmt.Sprintf("Gada_Go_Closure_%d", n)
		acc := rec + "_Access"
		// Per-call-site unique pointer-variable name. NOT `Go_C`: a Go
		// parameter literally named `go_c` capitalises to `Go_C` and would
		// collide with the pointer in the same scope (Gemini PR #23). The
		// `_Obj` suffix on the already-unique closure type name keeps it
		// collision-free against any parameter-derived local.
		objVar := rec + "_Obj"
		assocs := make([]string, len(ent.names))
		for i := range ent.names {
			assocs[i] = ent.names[i] + " => " + ent.names[i]
		}
		e.println(fmt.Sprintf(
			"function Gada_Allocate_Closure_%d (%s) return System.Address is",
			n, strings.Join(goParams(ent), "; ")))
		e.println("begin")
		e.indent++
		// Allocate + address-convert in one expression — no named local, so
		// nothing here can collide with a parameter named `go_c` etc.
		e.println(fmt.Sprintf(
			"return Gada_Closure_Addr_%d (new %s'(%s));",
			n, rec, strings.Join(assocs, ", ")))
		e.indent--
		e.println(fmt.Sprintf("end Gada_Allocate_Closure_%d;", n))

		e.println(fmt.Sprintf("procedure Gada_Go_Worker_%d is", n))
		e.indent++
		e.println(fmt.Sprintf(
			"%s : %s := %s_From_Address (Gada.Async.Scheduler.Closure (Gada.Async.Scheduler.Current));",
			objVar, acc, rec))
		for i := range ent.names {
			e.println(fmt.Sprintf("%s : constant %s := %s.%s;", ent.names[i], ent.types[i], objVar, ent.names[i]))
		}
		e.indent--
		e.println("begin")
		e.indent++
		e.println(fmt.Sprintf("%s_Free (%s);", rec, objVar))
		e.println(fmt.Sprintf("%s (%s);", ent.callee, strings.Join(ent.names, ", ")))
		e.indent--
		e.println(fmt.Sprintf("end Gada_Go_Worker_%d;", n))
	}
}

// zeroLiteralOf returns the Ada literal for the zero value of t. Used
// by the per-function panic-recover wrapper's exception path so a
// value-returning function still terminates with `return`. Mirrors the
// runtime instantiation defaults so a `recover()`-rescued function
// returns the same value its callers would observe on a normal-flow
// short-circuit.
// vectorEmptyInit returns the empty-vector initializer for
// vector-backed slice types ([]string → String_Vectors.Empty,
// []byte → Byte_Vectors.Empty). Their Ada subtypes are unconstrained,
// so every declaration of one needs an initializer.
func vectorEmptyInit(t ir.Type) string {
	st, ok := t.(*ir.SliceType)
	if !ok {
		return ""
	}
	switch st.Elem.(type) {
	case *ir.StringType:
		return "Gada.Std.Strings.String_Vectors.Empty"
	case *ir.ByteType:
		return "Gada.Std.Bytes.Byte_Vectors.Empty"
	}
	return ""
}

// rhsIRType recovers the IR type of a `:=` RHS for decl-initializer
// decisions (vector-backed slices and unconstrained String need one).
func (e *emitter) rhsIRType(x ir.Expr) ir.Type {
	switch x := x.(type) {
	case *ir.ZeroVal:
		return x.Type
	case *ir.Call:
		if len(x.ResultTypes) == 1 {
			return x.ResultTypes[0]
		}
	case *ir.IndexExpr:
		if elem, ok := e.sliceElemForExpr(x.X); ok {
			return elem
		}
	case *ir.SliceLit:
		return &ir.SliceType{Elem: x.Elem}
	case *ir.Convert:
		return x.To
	case *ir.BuiltinCall:
		switch x.Name {
		case "string":
			return &ir.StringType{}
		case "bytes":
			// []byte(s) conversion (Phase 7).
			return &ir.SliceType{Elem: &ir.ByteType{}}
		case "len", "cap":
			return &ir.IntType{}
		}
	}
	if t, ok := inferRHSType(x); ok {
		return t
	}
	return nil
}

// declInit returns the initializer for a bare (deferred) declaration:
// vector-backed slices get their empty vector, other unconstrained
// types (String) get their zero literal. "" means no initializer.
func declInit(t ir.Type) string {
	if init := vectorEmptyInit(t); init != "" {
		return init
	}
	return ""
}

func zeroLiteralOf(t ir.Type) string {
	switch t.(type) {
	case *ir.IntType:
		return "0"
	case *ir.BoolType:
		return "False"
	case *ir.Float64Type:
		return "0.0"
	case *ir.StringType:
		return `""`
	case *ir.AnyType:
		return anyPkg + ".Nil_Value"
	case *ir.ErrorType:
		return "null"
	}
	return "0"
}

// subpHeader returns the Ada header line for fn ("function Foo (...)
// return T is" or "procedure Bar (...) is"), the (renamed) Ada
// identifier, and ok=false if any part of the signature is
// unsupported.
func (e *emitter) subpHeader(fn *ir.Function) (string, string, bool) {
	name := adaIdent(fn.Name)

	// A method (Receiver != nil) is an overriding dispatch operation of
	// its receiver's tagged type (item 5c). Its header must match the
	// spec 5b declared exactly, so it comes from the same dispatchOpSpec
	// with the receiver as the controlling first parameter — only the
	// tail differs (` is` opens the body; `;` closed the spec).
	if fn.Receiver != nil {
		recv := "Self"
		if fn.Receiver.Name != "" {
			recv = adaIdent(fn.Receiver.Name)
		}
		// A body references its parameters by their original Go name; if
		// rendering would rename one to dodge a case-insensitive Ada
		// clash (with the receiver or another param), the body would bind
		// the wrong argument. Reject loudly until a Go-name → Ada-name
		// alias table lands (with direct method calls) rather than
		// silently mis-bind.
		if paramsCollide(recv, fn.Params) {
			e.fail(fmt.Errorf("emit: method %s has a parameter whose name collides case-insensitively with the receiver or another parameter (Ada identifiers are case-insensitive); rename the Go parameter — method-body emission for this shape is not yet supported", fn.Name))
			return "", name, false
		}
		header, err := e.dispatchOpSpec("overriding ", recv, adaIdent(fn.Receiver.Type), fn.Name, fn.Params, fn.Results, " is")
		if err != nil {
			e.fail(err)
			return "", name, false
		}
		return header, name, true
	}

	var params string
	if len(fn.Params) > 0 {
		ps := make([]string, 0, len(fn.Params))
		for i, p := range fn.Params {
			t, err := e.typeName(p.Type)
			if err != nil {
				e.fail(err)
				return "", name, false
			}
			ps = append(ps, paramAdaName(p, i)+" : "+t)
		}
		params = " (" + strings.Join(ps, "; ") + ")"
	}

	if len(fn.Results) == 0 {
		return "procedure " + name + params + " is", name, true
	}
	if isMultiResult(fn) {
		// Results become trailing out parameters (multi.go).
		outs, err := e.outResultParams(fn)
		if err != nil {
			e.fail(err)
			return "", name, false
		}
		if params == "" {
			params = " (" + strings.Join(outs, "; ") + ")"
		} else {
			params = strings.TrimSuffix(params, ")") + "; " + strings.Join(outs, "; ") + ")"
		}
		return "procedure " + name + params + " is", name, true
	}
	rt, err := e.typeName(fn.Results[0].Type)
	if err != nil {
		e.fail(err)
		return "", name, false
	}
	return "function " + name + params + " return " + rt + " is", name, true
}

// subpSpec renders fn's subprogram declaration (its header closed by
// `;` instead of opening a body with ` is`).
func (e *emitter) subpSpec(fn *ir.Function) (string, bool) {
	header, _, ok := e.subpHeader(fn)
	if !ok {
		return "", false
	}
	return strings.TrimSuffix(header, " is") + ";", true
}

// emitForwardSpecs declares every plain function of fns ahead of the
// bodies, so a body may call a function whose body comes later. Go's
// package-level functions have no declaration order (`g` may call `h`
// declared below it, and the two may be mutually recursive), but Ada
// resolves a name only against what is declared before it. With fewer
// than two plain functions no body can reach a later one (main's own
// body and the package initialisers come after them all), so the
// specs are left out. Methods are skipped: an overriding method's spec
// is already part of its type's declaration.
func (e *emitter) emitForwardSpecs(fns []*ir.Function) {
	var plain []*ir.Function
	for _, fn := range fns {
		if fn.Receiver == nil {
			plain = append(plain, fn)
		}
	}
	if len(plain) < 2 {
		return
	}
	for _, fn := range plain {
		spec, ok := e.subpSpec(fn)
		if !ok {
			return
		}
		e.println(spec)
	}
	e.println("")
}

// splitDecls peels the leading run of `Assign{Define:true}` off the
// front of body and returns them separately. Any `:=` later in the
// body falls through to emitAssign and is rejected as a Phase 1
// limitation.
func splitDecls(body []ir.Stmt, stop ...func(*ir.Assign) bool) ([]*ir.Assign, []ir.Stmt) {
	var decls []*ir.Assign
	i := 0
outer:
	for i < len(body) {
		a, ok := body[i].(*ir.Assign)
		if !ok || !a.Define {
			break
		}
		// A define that reads a name it is shadowing needs its own
		// scope (emitShadowingDefine), so it ends the run.
		if definesShadow(a) {
			break
		}
		for _, p := range stop {
			if p(a) {
				break outer
			}
		}
		// A define forwarding a multi-value call (`x := g(f())`)
		// needs f run as a statement first: it starts a new block.
		if len(stmtForwards(a)) > 0 {
			break
		}
		// So does one calling a function literal (closure.go).
		if definesCallLit(a) {
			break
		}
		decls = append(decls, a)
		i++
	}
	return decls, body[i:]
}

func (e *emitter) emitVarDecl(a *ir.Assign) {
	if e.err != nil {
		return
	}
	// `f := func(…) {…}` declares the nested subprogram F, and the
	// literals the initialiser calls are declared just before it
	// (closure.go).
	if lit := boundLit(a); lit != nil {
		e.emitLitSubprogram(lit)
		return
	}
	for _, fl := range exprLits(nil, a.RHS...) {
		e.emitLitSubprogram(fl)
	}
	// Comma-ok receive (`v, ok := <-c`, sub-item e) and comma-ok type
	// assertion (`v, ok := x.(T)`, item 6b) are the two 2-LHS-1-RHS
	// shapes emit accepts at the head of a function body. Detect them
	// before the single-LHS guard fires below, then dispatch to their
	// decl paths; everything else with multi-LHS still hits the
	// rejection.
	if len(a.LHS) == 2 && len(a.RHS) == 1 {
		switch r := a.RHS[0].(type) {
		case *ir.ChanRecv:
			if r.CommaOK {
				e.emitChanRecvDecl(a, r)
				return
			}
		case *ir.TypeAssert:
			if r.CommaOK {
				e.emitTypeAssertDecl(a, r)
				return
			}
		}
	}
	// Multi-value out-call (`data, err := os.ReadFile(p)`, a user
	// `q, r := divmod(a, b)`): declare each LHS with its result type
	// here, queue the call statement for the top of the body.
	if c, ok := isMultiCallAssign(a); ok {
		e.emitStdlibOutCallDecl(a, c)
		return
	}
	if isParallel(a) {
		e.emitParallelDefine(a)
		return
	}
	if len(a.LHS) != 1 || len(a.RHS) != 1 {
		e.fail(fmt.Errorf("emit: multi-value := not supported in Phase 1"))
		return
	}
	id, ok := a.LHS[0].(*ir.Ident)
	if !ok {
		e.fail(fmt.Errorf("emit: := lhs must be a plain identifier in Phase 1"))
		return
	}
	// `v := <-c` is the single-value channel-receive shape (sub-item d).
	// It can't follow the standard `V : T := <expr>` mold because
	// Receive is a procedure with an `out` Value parameter, not a
	// function. emitChanRecvDecl handles both single- and comma-ok
	// forms; CommaOK=true should never reach here (the 2-LHS branch
	// above intercepts), so a true value at this point means a
	// translate bug — surface it.
	if cr, ok := a.RHS[0].(*ir.ChanRecv); ok {
		if cr.CommaOK {
			e.fail(fmt.Errorf("emit: ChanRecv with CommaOK=true must arrive via 2-LHS Assign, got 1 LHS"))
			return
		}
		e.emitChanRecvDecl(a, cr)
		return
	}
	// Phase 7: `err := json.Unmarshal(data, &v)` — the call's second
	// argument is the out-target, so the define declares only the
	// error and the call statement runs at the top of the body with
	// the target appended as an out-arg.
	if c, ok := a.RHS[0].(*ir.Call); ok && len(c.ResultTypes) == 1 &&
		e.isJSONUnmarshal(c) {
		typ, terr := e.typeName(c.ResultTypes[0])
		if terr != nil {
			e.fail(terr)
			return
		}
		decl := adaIdent(id.Name) + " : " + typ
		if init := declInit(c.ResultTypes[0]); init != "" {
			decl += " := " + init
		}
		e.println(decl + ";")
		e.pendingHead = append(e.pendingHead,
			pendingHeadInit{outCall: &pendingOutCall{
				call: c, lhs: []string{adaIdent(id.Name)},
			}})
		e.deferredDecls[id.Name] = true
		return
	}
	typ, err := e.inferDeclType(a.RHS[0])
	if t := litIntKind(a); t != nil {
		typ, err = e.typeName(t)
	}
	if err != nil {
		// The RHS shape does not name a type; use *types.Info's.
		t := declaredType(a)
		if t == nil {
			e.fail(err)
			return
		}
		if typ, err = e.typeName(t); err != nil {
			e.fail(err)
			return
		}
	}
	// Local string vars are Unbounded_String (see populateLocals).
	rhsT := e.defineType(a)
	if _, isStr := rhsT.(*ir.StringType); isStr {
		typ = "Ada.Strings.Unbounded.Unbounded_String"
	}
	// `var x T` — Go guarantees the zero value, so scalars get an
	// explicit zero initializer; protected types and records
	// default-initialise on their own.
	if zv, ok := a.RHS[0].(*ir.ZeroVal); ok {
		// Local struct/record types default-initialise; scalars and
		// stdlib value types get an explicit zero literal (Go's
		// guaranteed zero value).
		_, isLocalStruct := e.structByName[nt2Name(zv.Type)]
		z := ""
		switch zv.Type.(type) {
		case *ir.StringType:
			// Declared as Unbounded_String (see populateLocals).
			z = "Ada.Strings.Unbounded.Null_Unbounded_String"
		case *ir.IntType, *ir.BoolType, *ir.Float64Type:
			z = zeroLiteralOf(zv.Type)
		default:
			// Stdlib scalar value types (time.Duration) zero to 0;
			// protected types default-initialise bare. A local
			// struct's record has no component defaults, so it gets
			// its zero aggregate.
			if nt, ok := zv.Type.(*ir.NamedType); ok && nt.Name == "Duration" {
				z = "0"
			}
			if isLocalStruct {
				var err error
				if z, err = e.goZero(zv.Type); err != nil {
					e.fail(err)
					return
				}
			}
		}
		if z != "" {
			e.println(adaIdent(id.Name) + " : " + typ + " := " + z + ";")
		} else {
			e.println(adaIdent(id.Name) + " : " + typ + ";")
		}
		return
	}
	// If the RHS reads an out-call result (or anything derived from
	// one), the value is not available until the body runs — declare
	// bare and queue the initialiser for the top of the body.
	if e.refsDeferred(a.RHS[0]) {
		decl := adaIdent(id.Name) + " : " + typ
		if _, isStr := rhsT.(*ir.StringType); isStr {
			decl += ` := Ada.Strings.Unbounded.To_Unbounded_String ("")`
		} else if init := declInit(rhsT); init != "" {
			decl += " := " + init
		}
		e.println(decl + ";")
		e.pendingHead = append(e.pendingHead, pendingHeadInit{
			lhs: adaIdent(id.Name), name: id.Name, rhs: a.RHS[0],
		})
		e.deferredDecls[id.Name] = true
		return
	}
	rhs := e.emitExpr(a.RHS[0])
	if _, isStr := rhsT.(*ir.StringType); isStr {
		rhs = "Ada.Strings.Unbounded.To_Unbounded_String (" + rhs + ")"
	}
	e.println(adaIdent(id.Name) + " : " + typ + " := " + rhs + ";")
}

// emitChanRecvDecl is the shared declarative-region emit for both
// `v := <-c` (sub-item d, CommaOK=false, OKName empty in pending
// queue) and `v, ok := <-c` (sub-item e, CommaOK=true, OKName set).
// It validates the chan operand, emits `V : T;` (and `OK : Boolean;`
// if comma-ok) at the current indent, and queues a pendingChanRecv
// for emitSubprogram to drain at body entry. Centralising the LHS
// validation + chan-elem resolution here keeps the two callers
// (single-value and comma-ok) using one path through the elem-type /
// pkg lookup, so a future widening (e.g. selector-typed chan operand)
// only changes one site.
func (e *emitter) emitChanRecvDecl(a *ir.Assign, cr *ir.ChanRecv) {
	vID, ok := a.LHS[0].(*ir.Ident)
	if !ok {
		e.fail(fmt.Errorf("emit: := lhs must be a plain identifier"))
		return
	}
	var okName string
	if cr.CommaOK {
		okID, ok := a.LHS[1].(*ir.Ident)
		if !ok {
			e.fail(fmt.Errorf("emit: comma-ok := second lhs must be a plain identifier"))
			return
		}
		okName = okID.Name
	}
	elem, ok := e.chanElemTypeOfExpr(cr.Chan)
	if !ok {
		e.fail(fmt.Errorf("emit: ChanRecv on non-chan or non-ident operand not supported in Phase 3"))
		return
	}
	tname, ok := e.chanAdaElemNameOfExpr(cr.Chan)
	if !ok {
		e.fail(fmt.Errorf("emit: ChanRecv: unknown element type name"))
		return
	}
	pkg, err := e.chanPkgForT(elem)
	if err != nil {
		e.fail(err)
		return
	}
	e.println(adaIdent(vID.Name) + " : " + tname + ";")
	if cr.CommaOK {
		e.println(adaIdent(okName) + " : Boolean;")
	}
	e.pendingRecvs = append(e.pendingRecvs, pendingChanRecv{
		LHSName: vID.Name,
		OKName:  okName,
		Chan:    cr.Chan,
		Pkg:     pkg,
	})
}

// emitTypeAssertDecl is the declarative-region emit for the comma-ok
// form `v, ok := x.(T)` (item 6b). It validates both LHS identifiers and
// the assertion target (same rules as the single-value form), emits
// `V : T := <zero of T>;` — Go binds the zero value of T when the
// assertion fails, so V is zero-initialised here and the body-side
// block only overwrites it on a match — plus `OK : Boolean;`, and
// queues a pendingTypeAssert for emitSubprogram to drain at body entry.
func (e *emitter) emitTypeAssertDecl(a *ir.Assign, ta *ir.TypeAssert) {
	vID, ok := a.LHS[0].(*ir.Ident)
	if !ok {
		e.fail(fmt.Errorf("emit: := lhs must be a plain identifier"))
		return
	}
	okID, ok := a.LHS[1].(*ir.Ident)
	if !ok {
		e.fail(fmt.Errorf("emit: comma-ok := second lhs must be a plain identifier"))
		return
	}
	// The operand is rendered twice (membership test + guarded
	// conversion), so it must be side-effect-free — enforce a plain
	// identifier rather than miscompile once call expressions land.
	if _, ok := ta.X.(*ir.Ident); !ok {
		e.fail(fmt.Errorf("emit: comma-ok assertion operand must be a plain identifier (got %T); it is rendered twice", ta.X))
		return
	}
	if e.isAnyExpr(ta.X) {
		e.emitAnyAssertDecl(vID.Name, okID.Name, ta)
		return
	}
	name, st, err := e.typeAssertTarget(ta.X, ta.Type)
	if err != nil {
		e.fail(err)
		return
	}
	zero, err := e.structZeroLit(name, st)
	if err != nil {
		e.fail(err)
		return
	}
	e.println(adaIdent(vID.Name) + " : " + name + " := " + zero + ";")
	e.println(adaIdent(okID.Name) + " : Boolean;")
	e.pendingAsserts = append(e.pendingAsserts, pendingTypeAssert{
		LHSName: vID.Name,
		OKName:  okID.Name,
		X:       ta.X,
		Target:  name,
	})
}

// structZeroLit renders the Go zero value of a struct as an Ada
// aggregate: `T'(null record)` when fieldless, otherwise every
// declared component at its zero value (the same fill emitStructLit
// applies to omitted keyed-literal fields, item 5a-iii).
func (e *emitter) structZeroLit(name string, st *ir.StructType) (string, error) {
	if len(st.Fields) == 0 {
		return name + "'(null record)", nil
	}
	parts := make([]string, 0, len(st.Fields))
	for _, f := range st.Fields {
		z, err := zeroValueFor(f.Type)
		if err != nil {
			return "", fmt.Errorf("emit: cannot zero struct %s field %q: %w", name, f.Name, err)
		}
		parts = append(parts, adaIdent(f.Name)+" => "+z)
	}
	return name + "'(" + strings.Join(parts, ", ") + ")", nil
}

// emitTypeAssertBlock lowers one queued `v, ok := x.(T)` at body entry:
// the membership test `OK := X in T'Class` (True iff the operand's tag
// is in T's class, RM 4.5.2 — no exception raised) followed by the
// guarded view conversion `if OK then V := T (X); end if;`. V was
// declared with its zero value, so a failed assertion leaves the zero,
// matching Go. The operand is rendered twice, so emitTypeAssertDecl
// only accepts a plain identifier operand.
func (e *emitter) emitTypeAssertBlock(pa pendingTypeAssert) {
	if pa.any != nil {
		e.emitAnyAssertBlock(pa)
		return
	}
	x := e.emitExpr(pa.X)
	ok := adaIdent(pa.OKName)
	e.println(ok + " := " + x + " in " + pa.Target + "'Class;")
	e.println("if " + ok + " then")
	e.indent++
	e.println(adaIdent(pa.LHSName) + " := " + pa.Target + " (" + x + ");")
	e.indent--
	e.println("end if;")
}

// emitTypeSwitch lowers a Go type switch `switch v := x.(type) { … }`
// (item 6c) to an Ada if/elsif/else chain of class-wide membership
// tests: `if X in T1'Class then … elsif X in T2'Class then … else …`.
// Inside a typed arm the switch variable is viewed as the case's type
// via a per-arm `declare V : T := T (X); begin … end;` block — safe
// because the membership test already proved the tag is in T'Class, so
// the view conversion cannot raise. In the default arm the variable is
// declared at the operand's own (class-wide) type, matching Go, where
// the switch variable keeps the switch expression's type there. The
// operand must be a plain identifier — it is rendered once per arm, so
// a side-effecting operand would be evaluated multiple times; reject
// anything else loudly. Case target validation reuses typeAssertTarget,
// so an interface/scalar target or a method-less-interface operand is a
// loud error, never invalid Ada.
func (e *emitter) emitTypeSwitch(s *ir.TypeSwitch) {
	if e.isAnyExpr(s.X) {
		e.emitAnyTypeSwitch(s)
		return
	}
	e.openSwitch()
	defer e.closeLoop()
	// A blank binding (`switch _ := x.(type)`) discards the variable;
	// translate already normalises it to "", but hand-built IR may not.
	v := s.Var
	if v == "_" {
		v = ""
	}
	switchV := &ir.TypeSwitch{X: s.X, Var: v, Cases: s.Cases}
	if _, ok := s.X.(*ir.Ident); !ok {
		e.fail(fmt.Errorf("emit: type switch operand must be a plain identifier (got %T); it is rendered once per arm", s.X))
		return
	}
	x := e.emitExpr(s.X)
	// Validate every typed arm up front so no partial chain is emitted
	// before a bad case fails.
	names := make([]string, len(s.Cases))
	for i, c := range s.Cases {
		if c.Type == nil {
			continue
		}
		name, _, err := e.typeAssertTarget(s.X, c.Type)
		if err != nil {
			e.fail(err)
			return
		}
		names[i] = name
	}
	typed := 0
	for _, c := range switchV.Cases {
		if c.Type != nil {
			typed++
		}
	}
	if typed == 0 {
		// No typed arms: the switch degenerates to its default body (or
		// nothing). Emit inline at the current position.
		for _, c := range switchV.Cases {
			if c.Type == nil {
				e.emitTypeSwitchArm(switchV, c, "")
			}
		}
		if len(switchV.Cases) == 0 {
			e.println("null;")
		}
		return
	}
	first := true
	for i, c := range switchV.Cases {
		if c.Type == nil {
			continue
		}
		kw := "elsif"
		if first {
			kw = "if"
			first = false
		}
		e.println(kw + " " + x + " in " + names[i] + "'Class then")
		e.indent++
		e.emitTypeSwitchArm(switchV, c, names[i])
		e.indent--
	}
	for _, c := range switchV.Cases {
		if c.Type != nil {
			continue
		}
		e.println("else")
		e.indent++
		e.emitTypeSwitchArm(switchV, c, "")
		e.indent--
	}
	e.println("end if;")
}

// emitTypeSwitchArm emits one type-switch arm's body at the current
// indent. When the switch binds a variable (Var non-empty), the body
// runs inside a per-arm `declare … begin … end;` block so V is scoped to
// the arm: at the case's type via the view conversion (`V : T := T (X)`)
// in a typed arm, or at the operand's own class-wide type in the default
// arm (`V : Speaker'Class := S` — Go binds the switch variable at the
// switch expression's type there, and a class-wide declaration is what
// makes uses of V in the default arm compile). An empty body still
// emits `null;` — Ada requires a statement between begin and end.
func (e *emitter) emitTypeSwitchArm(s *ir.TypeSwitch, c *ir.TypeSwitchCase, target string) {
	if s.Var == "" {
		e.emitStmtListOrNull(c.Body)
		return
	}
	// The variable's type in this arm: the case's type for a typed arm,
	// the operand's own type for default. emitTypeSwitch already
	// rejected a non-Ident operand, so the default lookup is safe; an
	// unknown operand type is still a loud error (never invalid Ada).
	armType := c.Type
	if target == "" {
		id := s.X.(*ir.Ident)
		t, ok := e.localTypes[id.Name]
		if !ok {
			e.fail(fmt.Errorf("emit: type switch default arm cannot resolve operand %s's type", id.Name))
			return
		}
		armType = t
	}
	tname, err := e.typeName(armType)
	if err != nil {
		e.fail(err)
		return
	}
	// Bind the switch variable for the arm's scope, restoring any
	// outer binding afterwards (mirrors the range-loop name binding).
	prev, had := e.localTypes[s.Var]
	e.localTypes[s.Var] = armType
	defer func() {
		if had {
			e.localTypes[s.Var] = prev
		} else {
			delete(e.localTypes, s.Var)
		}
	}()

	x := e.emitExpr(s.X)
	decl := adaIdent(s.Var) + " : " + tname + " := "
	if target != "" {
		decl += target + " (" + x + ")"
	} else {
		decl += x
	}
	e.println("declare")
	e.indent++
	e.println(decl + ";")
	e.indent--
	e.println("begin")
	e.indent++
	e.emitStmtListOrNull(c.Body)
	e.indent--
	e.println("end;")
}

// emitStmtListOrNull emits stmts at the current indent, or a `null;` when
// nothing executable was emitted (Ada requires at least one statement in
// a begin..end block, which empty bodies would otherwise produce).
func (e *emitter) emitStmtListOrNull(stmts []ir.Stmt) {
	if !e.emitStmtSeq(stmts) {
		e.println("null;")
	}
}

// emitStmtSeq emits a Go statement list at the current indent and
// reports whether it emitted any Ada statement (a DeferStmt emits none:
// it is hoisted). A `:=` in the middle of the list opens a Go scope that
// runs to the end of the enclosing block, so it lowers to an Ada
// `declare … begin <rest of the list> end;` block (emitScopedDefines).
func (e *emitter) emitStmtSeq(stmts []ir.Stmt) bool {
	emitted := false
	for i, s := range stmts {
		if a, ok := s.(*ir.Assign); ok && a.Define {
			if fwds := e.unhoisted(stmtForwards(a)); len(fwds) > 0 {
				// The forwarded call runs before the define's
				// block, which then scopes over the rest.
				e.emitWithForwards(fwds, func() { e.emitScopedDefines(stmts[i:]) })
				return true
			}
			e.emitScopedDefines(stmts[i:])
			return true
		}
		emitted = true
		e.emitStmt(s)
	}
	return emitted
}

// emitScopedDefines lowers stmts, which starts with a run of `:=`
// defines, to
//
//	declare
//	   <one declaration per define>
//	begin
//	   <deferred initialisers: out-calls, receives, comma-ok asserts>
//	   <the remaining statements>
//	end;
//
// Ada evaluates each declaration's initialiser when the block is
// entered, i.e. after the preceding statements ran: Go's "RHS evaluates
// at the := point". The head-of-body pending queues are saved and
// restored around the block so the block drains only its own entries.
func (e *emitter) emitScopedDefines(stmts []ir.Stmt) {
	if definesShadow(stmts[0].(*ir.Assign)) {
		e.emitShadowingDefine(stmts[0].(*ir.Assign), stmts[1:])
		return
	}
	// stmts[0] is always a define, even one holding a forwarded call
	// (its temps are already in scope): splitDecls would stop at it.
	decls, rest := splitDecls(stmts[1:])
	decls = append([]*ir.Assign{stmts[0].(*ir.Assign)}, decls...)
	savedRecvs, savedAsserts, savedHead := e.pendingRecvs, e.pendingAsserts, e.pendingHead
	e.pendingRecvs, e.pendingAsserts, e.pendingHead = nil, nil, nil
	e.println("declare")
	e.indent++
	for _, a := range decls {
		e.recordDefine(a)
		e.emitVarDecl(a)
	}
	e.indent--
	e.println("begin")
	e.indent++
	emitted := e.drainPending()
	if e.emitStmtSeq(rest) {
		emitted = true
	}
	if !emitted {
		e.println("null;")
	}
	e.indent--
	e.println("end;")
	e.pendingRecvs, e.pendingAsserts, e.pendingHead = savedRecvs, savedAsserts, savedHead
}

// drainPending emits the queued head-of-scope initialisers in source
// order — out-call statements and their dependents, then channel
// receives, then comma-ok type assertions — and reports whether it
// emitted anything.
func (e *emitter) drainPending() bool {
	emitted := len(e.pendingRecvs) > 0 || len(e.pendingAsserts) > 0 ||
		len(e.pendingHead) > 0
	e.emitPendingHead()
	for _, pr := range e.pendingRecvs {
		e.emitChanRecvBlock(pr)
	}
	for _, pa := range e.pendingAsserts {
		e.emitTypeAssertBlock(pa)
	}
	e.pendingRecvs, e.pendingAsserts = nil, nil
	return emitted
}

// inferDeclType maps a `:=` RHS to its Ada type name. Phase 1
// supported literal RHS; Phase 2 also accepts a slice composite
// literal (whose element type is on the node, so no *types.Info
// plumbing is needed). Anything else still defers — full RHS-typing
// arrives with the type-info plumbing in a later phase.
// argIdent returns the name of x when x is a bare identifier.
func argIdent(x ir.Expr) string {
	if id, ok := x.(*ir.Ident); ok {
		return id.Name
	}
	return ""
}

func (e *emitter) inferDeclType(x ir.Expr) (string, error) {
	switch x := x.(type) {
	case *ir.Lit:
		switch x.Kind {
		case ir.LitInt:
			return adaInt, nil
		case ir.LitString:
			return "String", nil
		case ir.LitBool:
			return "Boolean", nil
		case ir.LitFloat:
			return "Long_Float", nil
		}
		return "", fmt.Errorf("emit: unknown literal kind %q", x.Kind)
	case *ir.SliceLit:
		pkg, err := slicePkgFor(x.Elem)
		if err != nil {
			return "", err
		}
		return pkg + ".Slice", nil
	case *ir.MapLit:
		pkg, err := mapPkgFor(&ir.MapType{Key: x.Key, Value: x.Value})
		if err != nil {
			return "", err
		}
		return pkg + ".Map", nil
	case *ir.MakeChan:
		pkg, err := e.chanPkgForT(x.Elem)
		if err != nil {
			return "", err
		}
		return pkg + ".Channel", nil
	case *ir.MakeSlice:
		return e.typeName(&ir.SliceType{Elem: x.Elem})
	case *ir.StructLit:
		// The literal names its own record type; no *types.Info needed.
		return adaIdent(x.TypeName), nil
	case *ir.TypeAssert:
		// `v := x.(T)` binds v to the asserted type T.
		return e.typeName(x.Type)
	case *ir.Convert:
		return e.typeName(x.To)
	case *ir.ZeroVal:
		return e.typeName(x.Type)
	case *ir.Call:
		// Stdlib package call in expression position; the result
		// type was resolved at translate time from *types.Info.
		if len(x.ResultTypes) == 1 && x.ResultTypes[0] != nil {
			return e.typeName(x.ResultTypes[0])
		}
		return "", fmt.Errorf("emit: call result type unknown (needs a single-value stdlib call)")
	case *ir.IndexExpr:
		// `v := s[i]` binds v to the slice's element type.
		if elem, ok := e.sliceElemForExpr(x.X); ok {
			return e.typeName(elem)
		}
		return "", fmt.Errorf("emit: := from index expr of unknown slice type")
	case *ir.BuiltinCall:
		switch x.Name {
		case "string":
			return "String", nil
		case "bytes":
			// []byte(s) conversion (Phase 7).
			return "Gada.Std.Bytes.Byte_Slice", nil
		case "len", "cap":
			return adaInt, nil
		case "recover":
			return anyPkg + ".Any_Value", nil
		case "append":
			if st, ok := e.localTypes[argIdent(x.Args[0])]; ok {
				if sl, ok := st.(*ir.SliceType); ok {
					return e.typeName(sl)
				}
			}
			return "", fmt.Errorf("emit: := from append of unknown slice type")
		}
		return "", fmt.Errorf("emit: := from builtin %q not supported", x.Name)
	}
	return "", fmt.Errorf("emit: := requires a literal or composite RHS, got %T", x)
}

// --- statements -----------------------------------------------------------

func (e *emitter) emitStmt(s ir.Stmt) {
	if e.err != nil {
		return
	}
	// `g(f())` with a multi-value f: run f first, into temps (multi.go).
	if fwds := e.unhoisted(stmtForwards(s)); len(fwds) > 0 {
		e.emitWithForwards(fwds, func() { e.emitStmt(s) })
		return
	}
	// A function literal the statement calls is declared in a block
	// around it (closure.go).
	if e.emitWithLits(s) {
		return
	}
	switch s := s.(type) {
	case *ir.Assign:
		e.emitAssign(s)
	case *ir.If:
		e.emitIf(s)
	case *ir.For:
		e.emitFor(s)
	case *ir.Return:
		e.emitReturn(s)
	case *ir.Call:
		e.emitCallStmt(s)
	case *ir.ExprStmt:
		e.emitExprStmt(s)
	case *ir.BuiltinCall:
		e.emitBuiltinStmt(s)
	case *ir.RangeStmt:
		e.emitRangeStmt(s)
	case *ir.Branch:
		e.emitBranch(s)
	case *ir.DeferStmt:
		// The closure and its Defer_Block were hoisted to the
		// declarative region (defer.go); here the defer statement
		// runs: it evaluates the arguments and arms the site.
		e.emitDeferArm(s)
	case *ir.GoStmt:
		// The entry-point scaffolding was hoisted to the unit's
		// outermost declarative region (emitGoEntryDecls: never the
		// spawning frame, which may end before the goroutine runs); the
		// inline Spawn assignment must remain at
		// the original position because Go's `go f(...)` creates the
		// goroutine *here*, not at scope entry — and, for the with-args
		// form, the arguments are snapshotted *here* too (Allocate_
		// Closure_<n> runs at the spawn site). Names are looked up from
		// the file-wide goIndex (populated by the walkStmt pre-pass) so
		// AST-node identity drives the number, not visit order.
		n := e.goIndex[s]
		if call, ok := s.Call.(*ir.Call); ok {
			// The hoisted entry point calls the package-level function
			// of this name; a variable of the same name (a function
			// value, which the spawning frame may hold) is not what it
			// would reach.
			if id, ok := call.Fun.(*ir.Ident); ok {
				if _, isVar := e.localTypes[id.Name]; isVar {
					e.fail(e.goCalleeError(call.Fun))
					return
				}
			}
		}
		if call, ok := s.Call.(*ir.Call); ok && len(call.Args) > 0 {
			args := make([]string, 0, len(call.Args))
			for _, a := range call.Args {
				args = append(args, e.emitExpr(a))
			}
			e.println(fmt.Sprintf(
				"Gada_Unused_G := Gada.Async.Scheduler.Spawn (Gada_Go_Worker_%d'Unrestricted_Access, Gada_Allocate_Closure_%d (%s));",
				n, n, strings.Join(args, ", ")))
		} else {
			e.println(fmt.Sprintf(
				"Gada_Unused_G := Gada.Async.Scheduler.Spawn (Gada_Go_Closure_%d'Unrestricted_Access);",
				n))
		}
	case *ir.ChanSend:
		e.emitChanSend(s)
	case *ir.SelectStmt:
		e.emitSelectStmt(s)
	case *ir.TypeSwitch:
		e.emitTypeSwitch(s)
	default:
		e.fail(fmt.Errorf("emit: unsupported stmt %T", s))
	}
}

// emitBuiltinStmt handles statement-position BuiltinCalls. The only
// stmt-position cases Phase 2 emits are `delete(m, k)` (side-effecting
// map mutation) and `panic(x)` (deferred to Item 8). Phase 3 widens
// the set with `close(c)` (channel close — the only legal expression
// position for `close` in Go is statement-position too). Anything
// else falls through to the expression dispatch followed by a
// semicolon.
func (e *emitter) emitBuiltinStmt(b *ir.BuiltinCall) {
	switch b.Name {
	case "delete":
		expr := e.emitMapBuiltin(b)
		if expr == "" {
			return
		}
		e.println(expr + ";")
	case "panic":
		e.emitPanicStmt(b)
	case "recover":
		e.emitRecoverStmt()
	case "close":
		e.emitChanClose(b)
	default:
		e.fail(fmt.Errorf("emit: builtin %q at statement position not supported in Phase 2", b.Name))
	}
}

// emitChanClose lowers `close(c)` to `Channels_Of_T.Close (C);`. The
// chan operand must be a bare Ident resolvable through localTypes
// (same constraint as ChanSend / ChanRecv); selector- or call-typed
// chans need *types.Info plumbing that arrives in a later phase.
// Subsequent receives on the closed channel return the runtime's
// "zero-value with OK=False" signal, matching Go's spec.
func (e *emitter) emitChanClose(b *ir.BuiltinCall) {
	if len(b.Args) != 1 {
		e.fail(fmt.Errorf("emit: close takes exactly 1 arg, got %d", len(b.Args)))
		return
	}
	pkg, ok := e.chanPkgForExpr(b.Args[0])
	if !ok {
		e.fail(fmt.Errorf("emit: close on non-chan or non-ident operand not supported in Phase 3"))
		return
	}
	c := e.emitExpr(b.Args[0])
	e.println(pkg + ".Close (" + c + ");")
}

func (e *emitter) emitAssign(a *ir.Assign) {
	if a.Define {
		// Statement lists route every define through
		// emitScopedDefines; a define reaching here sits in a
		// single-statement position (a for-loop init or post that is
		// not the trivial counting loop).
		e.fail(fmt.Errorf("emit: := in this position is not supported (only in a statement list or an if/for head)"))
		return
	}
	// Phase 7: a 1-LHS plain assignment of json.Unmarshal
	// (`err = json.Unmarshal(data, &v)`) emits the call with the LHS
	// as the trailing out-arg — the target is a source argument, not
	// a result, so this is `Gada.Std.Json.Unmarshal (Data, V, Err);`.
	if c, ok := a.RHS[0].(*ir.Call); ok && len(a.LHS) == 1 &&
		e.isJSONUnmarshal(c) {
		args := make([]string, 0, len(c.Args)+1)
		for _, arg := range c.Args {
			args = append(args, e.emitExpr(arg))
		}
		args = append(args, e.emitExpr(a.LHS[0]))
		e.println(e.emitExpr(c.Fun) + " (" + strings.Join(args, ", ") + ");")
		return
	}
	// A multi-value plain assignment of an out-call
	// (`n, err = conn.Read(buf)`, `q, r = divmod(a, b)`) emits the
	// call statement with the LHS as trailing out-params — same shape
	// as the define, minus the declarations (multi.go).
	if c, ok := isMultiCallAssign(a); ok {
		e.emitMultiCallAssign(a, c)
		return
	}
	if isParallel(a) {
		e.emitParallelAssign(a)
		return
	}
	if len(a.LHS) != 1 || len(a.RHS) != 1 {
		e.fail(fmt.Errorf("emit: multi-value assignment not supported in Phase 1"))
		return
	}
	if id, ok := a.LHS[0].(*ir.Ident); ok && id.Name == "_" {
		e.emitBlankAssign(a)
		return
	}
	// Special case: `m[k] = v` on a map type lowers to a runtime
	// `Insert (M, K, V)` call rather than a `:=` assignment to a
	// non-existent l-value. The map's `Get` always returns by-value;
	// you can't assign to it.
	//
	// `s[i] = v` on a slice has the same problem: `Element` returns
	// by-value too, so the default `lhs := rhs` path would emit the
	// invalid `Slices_Of_T.Element (S, I + 1) := V;`. Route through
	// `Set_Element` (Index is 1-based on the Ada side, matching the
	// rest of the slice dispatch in this emitter).
	if ix, ok := a.LHS[0].(*ir.IndexExpr); ok {
		if pkg, ok := e.mapPkgForExpr(ix.X); ok {
			m := e.emitExpr(ix.X)
			k := e.emitExpr(ix.Index)
			v := e.emitExpr(a.RHS[0])
			e.println(pkg + ".Insert (" + m + ", " + k + ", " + v + ");")
			return
		}
		if pkg, ok := e.slicePkgForExpr(ix.X); ok {
			s := e.emitExpr(ix.X)
			i := e.emitExpr(ix.Index)
			v := e.emitExpr(a.RHS[0])
			// []string and []byte use a vector: Replace_Element (not
			// the Slices generic's Set_Element); a string value wraps
			// back into Unbounded_String.
			if elem, ok := e.sliceElemForExpr(ix.X); ok {
				switch elem.(type) {
				case *ir.StringType:
					e.println(pkg + ".Replace_Element (" + s + ", " + rtIndex(i) + ", " +
						"Ada.Strings.Unbounded.To_Unbounded_String (" + v + "));")
					return
				case *ir.ByteType:
					e.println(pkg + ".Replace_Element (" + s + ", " + rtIndex(i) + ", " + v + ");")
					return
				}
			}
			e.println(pkg + ".Set_Element (" + s + ", " + rtIndex(i) + ", " + v + ");")
			return
		}
	}
	// The LHS of an assignment is an l-value: never wrap it in
	// To_String even when it is an unbounded string local.
	lhs := e.emitExpr(a.LHS[0])
	if id, ok := a.LHS[0].(*ir.Ident); ok && e.unboundedStrings[id.Name] {
		lhs = adaIdent(id.Name)
	}
	rhs := e.emitExpr(a.RHS[0])
	if id, ok := a.LHS[0].(*ir.Ident); ok && e.unboundedStrings[id.Name] {
		rhs = "Ada.Strings.Unbounded.To_Unbounded_String (" + rhs + ")"
	}
	e.println(lhs + " := " + rhs + ";")
}

// emitBlankAssign lowers `_ = expr`: Go evaluates expr and discards
// the value. `_` is not an Ada name, so expr initialises a throw-away
// constant in its own declare block:
//
//	declare
//	   Discard_N : constant T := Expr;
//	   pragma Unreferenced (Discard_N);
//	begin
//	   null;
//	end;
//
// A bare identifier (`_ = x`, the "silence unused" idiom) has no side
// effects and lowers to `null;`, so it needs no type.
func (e *emitter) emitBlankAssign(a *ir.Assign) {
	if _, isIdent := a.RHS[0].(*ir.Ident); isIdent {
		e.println("null;")
		return
	}
	t := declaredType(a)
	if t == nil {
		t = e.rhsIRType(a.RHS[0])
	}
	if t == nil {
		e.fail(fmt.Errorf("emit: `_ = expr`: the type of expr is unknown (needs *types.Info)"))
		return
	}
	typ, err := e.typeName(t)
	if err != nil {
		e.fail(err)
		return
	}
	rhs := e.emitExpr(a.RHS[0])
	e.discardSeq++
	name := fmt.Sprintf("Gada_Discard_%d", e.discardSeq)
	e.println("declare")
	e.indent++
	e.println(name + " : constant " + typ + " := " + rhs + ";")
	e.println("pragma Unreferenced (" + name + ");")
	e.indent--
	e.println("begin")
	e.indent++
	e.println("null;")
	e.indent--
	e.println("end;")
}

func (e *emitter) emitIf(s *ir.If) {
	if s.Init != nil {
		// `if init; cond {…}`: the init runs first and anything it
		// declares scopes over the whole if/else chain, exactly the
		// scope of a declare block wrapping the init and the if.
		bare := *s
		bare.Init = nil
		if a, ok := s.Init.(*ir.Assign); ok && a.Define {
			if fwds := e.unhoisted(stmtForwards(a)); len(fwds) > 0 {
				e.emitWithForwards(fwds, func() { e.emitScopedDefines([]ir.Stmt{a, &bare}) })
				return
			}
			e.emitScopedDefines([]ir.Stmt{a, &bare})
			return
		}
		e.emitStmt(s.Init)
		e.emitIf(&bare)
		return
	}
	cond := e.emitExpr(s.Cond)
	e.println("if " + cond + " then")
	e.indent++
	e.emitStmtListOrNull(s.Then)
	e.indent--
	e.emitElseChain(s.Else)
}

// emitElseChain handles the `else` / `elsif` cascade. A single
// nested *ir.If becomes `elsif`; everything else becomes a plain
// `else` block. The recursion folds chains of `else if` statements
// into a single Ada if/elsif/else/end-if construct.
func (e *emitter) emitElseChain(els []ir.Stmt) {
	if len(els) == 0 {
		e.println("end if;")
		return
	}
	if len(els) == 1 {
		// An `else if` folds into `elsif` unless it has its own init
		// statement, which needs a scope of its own under `else`, or
		// its condition calls a function literal, whose subprogram is
		// declared in a block around the nested if (closure.go).
		if nested, ok := els[0].(*ir.If); ok && nested.Init == nil &&
			len(stmtForwards(nested)) == 0 && len(exprLits(nil, nested.Cond)) == 0 {
			e.println("elsif " + e.emitExpr(nested.Cond) + " then")
			e.indent++
			e.emitStmtListOrNull(nested.Then)
			e.indent--
			e.emitElseChain(nested.Else)
			return
		}
	}
	e.println("else")
	e.indent++
	e.emitStmtListOrNull(els)
	e.indent--
	e.println("end if;")
}

func (e *emitter) emitReturn(r *ir.Return) {
	if e.bodyExit != "" {
		// A single named result read after the deferred calls ran
		// (emitSubprogram): store the operand, then leave the block.
		if len(r.Results) > 1 {
			e.fail(fmt.Errorf("emit: return with %d operands in a single-result function", len(r.Results)))
			return
		}
		if len(r.Results) == 1 {
			e.emitStmt(&ir.Assign{LHS: []ir.Expr{&ir.Ident{Name: e.resultRef(e.curFn, 0)}}, RHS: r.Results})
		}
		e.println("exit " + e.bodyExit + ";")
		return
	}
	if len(r.Results) == 0 && e.curFn != nil && len(e.curFn.Results) == 1 &&
		hasNamedResults(e.curFn) {
		// Bare return with a named single result (multi.go).
		e.println("return " + e.emitExpr(&ir.Ident{Name: e.resultRef(e.curFn, 0)}) + ";")
		return
	}
	if isMultiResult(e.curFn) {
		e.emitMultiReturn(e.curFn, r)
		return
	}
	if len(r.Results) == 0 {
		if e.inMainExitLoop {
			e.println("exit " + mainExitLabel + ";")
			return
		}
		e.println("return;")
		return
	}
	if len(r.Results) > 1 {
		e.fail(fmt.Errorf("emit: return with %d operands in a single-result function", len(r.Results)))
		return
	}
	if e.curPanicFrame && hasNamedResults(e.curFn) {
		// `return v` with a named result stores v in it first (Go's
		// rule): a deferred call that panics after the return and is
		// recovered leaves the function returning that result, which
		// the frame's handler reads.
		name := e.resultRef(e.curFn, 0)
		e.emitStmt(&ir.Assign{LHS: []ir.Expr{&ir.Ident{Name: name}}, RHS: r.Results})
		e.println("return " + e.emitExpr(&ir.Ident{Name: name}) + ";")
		return
	}
	if e.curPanicFrame {
		// A deferred call may panic after the return and be recovered:
		// the function then returns this value (anyval.go).
		v := e.emitExpr(r.Results[0])
		if _, isStr := e.curFn.Results[0].Type.(*ir.StringType); isStr {
			e.println(resultSlot + " := Ada.Strings.Unbounded.To_Unbounded_String (" + v + ");")
		} else {
			e.println(resultSlot + " := " + v + ";")
		}
		e.println("return " + e.resultValue(e.curFn) + ";")
		return
	}
	e.println("return " + e.emitExpr(r.Results[0]) + ";")
}

func (e *emitter) emitFor(f *ir.For) {
	// Bare `for { ... }`.
	if f.Init == nil && f.Cond == nil && f.Post == nil {
		lf := e.openLoop(f.Body)
		defer e.closeLoop()
		e.println(lf.head() + "loop")
		e.indent++
		e.emitStmtListOrNull(f.Body)
		e.emitContinueLabel(lf)
		e.indent--
		e.println(lf.end())
		return
	}
	// Trivial integer for: `for V := S; V < E; V = V + 1 { ... }`,
	// when an Ada for loop's once-evaluated bounds and constant
	// parameter are unobservable (forloop.go).
	if v, start, end, ok := matchTrivialFor(f); ok && e.countingLoopStable(v, end, f.Body) {
		// `for y := y; …` reads the outer y in its init, but an Ada
		// loop parameter is not visible in its own range only because
		// the name is still being declared ("cannot be used before end
		// of its declaration"): the start goes through a hidden object
		// declared before the loop, as for a shadowing := (shadow.go).
		if mentionsAny([]ir.Expr{start}, lowerSet([]string{v})) {
			e.println("declare")
			e.indent++
			tp, ok := e.declareTemp("Shadow", &ir.IntType{}, e.emitExpr(start))
			if !ok {
				return
			}
			e.indent--
			e.println("begin")
			e.indent++
			e.emitFor(&ir.For{
				Init: &ir.Assign{
					LHS:    f.Init.(*ir.Assign).LHS,
					RHS:    []ir.Expr{&ir.Ident{Name: tp.goName}},
					Define: true,
				},
				Cond: f.Cond, Post: f.Post, Body: f.Body,
			})
			e.indent--
			e.println("end;")
			return
		}
		loopT := &ir.IntType{}
		if it, ok := e.defineType(f.Init.(*ir.Assign)).(*ir.IntType); ok {
			loopT = it
		}
		tName := intsUnit + "." + intsName(loopT)
		lo, hi := e.emitExpr(start), e.emitBinOperand(end)
		// `End - 1` wraps when End is its kind's minimum (0 for an
		// unsigned kind, T'First for a signed one), turning a loop Go
		// never enters into a near-endless one, so the loop runs only
		// when Start < End. A non-negative literal End cannot be the
		// minimum, except 0 for an unsigned kind. End is a pure,
		// stable expression here (countingLoopStable), so reading it
		// in both the guard and the range is unobservable.
		_, signed := unsignedOf[intsName(loopT)]
		safeLit := isDecimalLit(hi) && (signed || hi != "0")
		guard := !safeLit
		if guard {
			e.println("if " + lo + " < " + hi + " then")
			e.indent++
		}
		lf := e.openLoop(f.Body)
		defer e.closeLoop()
		header := lf.head() + "for " + adaIdent(v) +
			" in " + tName + " range " + lo + " .. " + hi + " - 1 loop"
		e.println(header)
		e.indent++
		e.emitStmtListOrNull(f.Body)
		e.emitContinueLabel(lf)
		e.indent--
		e.println(lf.end())
		if guard {
			e.indent--
			e.println("end if;")
		}
		return
	}
	e.emitGeneralFor(f)
}

// matchTrivialFor recognises the `for V := <start>; V < <end>; V = V
// + 1 { ... }` shape and returns its components. Anything else
// returns ok=false so the caller can fall back to an error.
func matchTrivialFor(f *ir.For) (string, ir.Expr, ir.Expr, bool) {
	initA, ok := f.Init.(*ir.Assign)
	if !ok || !initA.Define || len(initA.LHS) != 1 || len(initA.RHS) != 1 {
		return "", nil, nil, false
	}
	initIdent, ok := initA.LHS[0].(*ir.Ident)
	if !ok {
		return "", nil, nil, false
	}
	v := initIdent.Name

	cond, ok := f.Cond.(*ir.BinOp)
	if !ok || cond.Op != "<" {
		return "", nil, nil, false
	}
	condIdent, ok := cond.X.(*ir.Ident)
	if !ok || condIdent.Name != v {
		return "", nil, nil, false
	}

	postA, ok := f.Post.(*ir.Assign)
	if !ok || postA.Define || len(postA.LHS) != 1 || len(postA.RHS) != 1 {
		return "", nil, nil, false
	}
	postIdent, ok := postA.LHS[0].(*ir.Ident)
	if !ok || postIdent.Name != v {
		return "", nil, nil, false
	}
	postBin, ok := postA.RHS[0].(*ir.BinOp)
	if !ok || postBin.Op != "+" {
		return "", nil, nil, false
	}
	postX, _ := postBin.X.(*ir.Ident)
	postY, _ := postBin.Y.(*ir.Lit)
	if postX == nil || postX.Name != v || postY == nil ||
		postY.Kind != ir.LitInt || postY.Value != "1" {
		return "", nil, nil, false
	}
	return v, initA.RHS[0], cond.Y, true
}

func (e *emitter) emitCallStmt(c *ir.Call) {
	if isFmtPrintln(c.Fun) {
		e.emitFmtPrintln(c)
		return
	}
	// Phase 7 item 2b: bare `json.Unmarshal(data, &v);` on a struct
	// target (rewritten to Json_Unmarshal_T) — discard the error into
	// a block-local and pass the target as the trailing out-arg.
	if id, ok := c.Fun.(*ir.Ident); ok &&
		strings.HasPrefix(id.Name, "Json_Unmarshal_") {
		e.println("declare")
		e.indent++
		e.println("Gada_Err : Gada.Std.Errors.Error_Access;")
		e.println("begin")
		e.indent++
		args := make([]string, 0, len(c.Args)+1)
		for _, a := range c.Args {
			args = append(args, e.emitExpr(a))
		}
		args = append(args, "Gada_Err")
		e.println(e.emitExpr(c.Fun) + " (" + strings.Join(args, ", ") + ");")
		e.indent--
		e.println("end;")
		e.indent--
		return
	}
	// A selector-headed call whose prefix is a stdlib import name
	// (`strings.ToUpper(s)`) is a qualified package call, not a method
	// call: emit `Gada.Std.Strings.To_Upper (S);`.
	if sel, ok := c.Fun.(*ir.Selector); ok {
		if id, ok := sel.X.(*ir.Ident); ok {
			if _, isStdlib := e.stdlibImports[id.Name]; isStdlib {
				fun := e.emitExpr(c.Fun)
				args := e.stdlibCallArgs(c)
				// Phase 7: bare `json.Unmarshal(data, &v);` statement
				// — discard the error into a block-local and pass the
				// target as the trailing out-arg.
				if sel.Sel == "HandleFunc" && len(c.Args) == 2 {
					if hid, ok := c.Args[1].(*ir.Ident); ok &&
						e.funcByName[hid.Name] != nil {
						args[1] = args[1] + "'Access"
					}
				}
				if e.isJSONUnmarshal(c) {
					e.println("declare")
					e.indent++
					e.println("Gada_Err : Gada.Std.Errors.Error_Access;")
					e.println("begin")
					e.indent++
					args = append(args, "Gada_Err")
					e.println(fun + " (" + strings.Join(args, ", ") + ");")
					e.indent--
					e.println("end;")
					e.indent--
					return
				}
				if len(args) == 0 {
					e.println(fun + ";")
				} else {
					e.println(fun + " (" + strings.Join(args, ", ") + ");")
				}
				return
			}
		}
		// Phase 6: a method call on a Gada.Std.Sync value (`mu.Lock()`,
		// `wg.Add(1)`) lowers to the protected dot-call `Mu.Lock;` /
		// `Wg.Add (1);` — these are protected operations, not dispatching
		// primitives, so they bypass the interface-method check below.
		if id, ok := sel.X.(*ir.Ident); ok {
			_, syncImported := e.stdlibImports["sync"]
			localType := e.localTypeNames[nt2Name(e.localTypes[id.Name])]
			if nt, ok := e.localTypes[id.Name].(*ir.NamedType); ok &&
				syncTypeNames[nt.Name] && syncImported && !localType {
				e.emitSyncMethodCall(nt.Name, sel, c.Args)
				return
			}
		}
		// Phase 8 wave 4: a method call on a wave-4 crypto value in
		// statement position (`mac.Write(msg)`) lowers to the prefix
		// call `Gada.Std.Crypto.Hmac.Write (Mac, Msg);`.
		if s, ok := e.cryptoMethodCall(c); ok {
			e.println(s + ";")
			return
		}
		// Phase 7: a method call on a Gada.Std.Net value
		// (`conn.Write(b)`) lowers to the routed protected dot-call
		// `Conn.all.Write (B);` — same shape as the sync branch above.
		if netFun, ok := e.netMethodCall(sel); ok {
			args := make([]string, 0, len(c.Args))
			for _, a := range c.Args {
				args = append(args, e.emitExpr(a))
			}
			if len(args) == 0 {
				e.println(netFun + ";")
			} else {
				e.println(netFun + " (" + strings.Join(args, ", ") + ");")
			}
			return
		}
		// Phase 7: net/http method call in statement position
		// (`w.Write(b)` discarding the (int, error) results) — the Ada
		// protected op has out-params, so wrap in a block with locals.
		if httpFun, ok := e.httpMethodCall(sel); ok {
			args := make([]string, 0, len(c.Args))
			for _, a := range c.Args {
				args = append(args, e.emitExpr(a))
			}
			if len(c.ResultTypes) == 2 {
				e.println("declare")
				e.indent++
				e.println("Gada_N : Natural;")
				e.println("Gada_Err : Gada.Std.Errors.Error_Access;")
				e.println("begin")
				e.indent++
				args = append(args, "Gada_N", "Gada_Err")
				e.println(httpFun + " (" + strings.Join(args, ", ") + ");")
				e.indent--
				e.println("end;")
				e.indent--
			} else if len(args) == 0 {
				e.println(httpFun + ";")
			} else {
				e.println(httpFun + " (" + strings.Join(args, ", ") + ");")
			}
			return
		}
		// Otherwise `x.M(args)` is a method call (package-qualified calls
		// other than stdlib ones are not supported). It emits as the Ada
		// prefixed-view `X.M`, which is a valid primitive-operation call
		// only when M is a dispatch operation — an interface method, which
		// 5b-i declares as an abstract op and 5c bodies as an overriding
		// primitive. A call to a method that is *not* part of any interface
		// has no emitted subprogram, so `X.M` would dangle; reject it
		// loudly rather than emit uncompilable Ada. Direct calls to
		// non-dispatching methods ride a later item.
		if !e.dispatchMethodNames[sel.Sel] {
			e.fail(fmt.Errorf("emit: method call to %q: only interface (dispatching) methods are callable yet; a direct call to a non-interface method is not supported", sel.Sel))
			return
		}
	}
	if len(c.ResultTypes) > 1 {
		// A user multi-value call whose results are discarded.
		e.emitDiscardedMultiCall(c)
		return
	}
	if len(c.ResultTypes) == 1 {
		// A user single-result call whose result is discarded (`f()`
		// as a statement): f is an Ada function, which Ada cannot
		// call as a statement, so it lowers like `_ = f()`.
		e.emitBlankAssign(&ir.Assign{
			LHS:   []ir.Expr{&ir.Ident{Name: "_"}},
			RHS:   []ir.Expr{c},
			Types: c.ResultTypes,
		})
		return
	}
	fun := e.emitExpr(c.Fun)
	args := make([]string, 0, len(c.Args))
	for _, a := range c.Args {
		args = append(args, e.emitExpr(a))
	}
	if len(args) == 0 {
		e.println(fun + ";")
		return
	}
	e.println(fun + " (" + strings.Join(args, ", ") + ");")
}

// emitSyncMethodCall lowers a statement-position method call on a
// Gada.Std.Sync value. The member goes through goNameToAdaMember like
// every stdlib name (RLock -> R_Lock, TryLock -> Try_Lock, Do -> Do_K);
// Mutex/RWMutex/WaitGroup/Once are tagged, so the call is the Ada
// prefixed form `Mu.Lock;`. Cond is an untagged record whose methods
// are package-level procedures: `Gada.Std.Sync.Wait (C);`.
func (e *emitter) emitSyncMethodCall(typ string, sel *ir.Selector, argExprs []ir.Expr) {
	recv := e.emitExpr(sel.X)
	member := goNameToAdaMember(sel.Sel)
	if typ == "Cond" {
		e.println("Gada.Std.Sync." + member + " (" + recv + ");")
		return
	}
	switch member {
	case "Try_Lock", "Try_R_Lock":
		// Boolean function; Go lets a statement discard the result.
		e.println("if " + recv + "." + member + " then")
		e.indent++
		e.println("null;")
		e.indent--
		e.println("end if;")
		return
	case "Do_K":
		// once.Do(f): Do_K takes an access-to-procedure, so f must name
		// a function declared in this file (closures are not values yet).
		id, ok := argExprs[0].(*ir.Ident)
		if !ok || !e.isFileFunction(id.Name) {
			e.fail(fmt.Errorf("emit: sync.Once.Do: argument must name a top-level function (func literals as values are not supported yet)"))
			return
		}
		e.println(recv + ".Do_K (" + e.emitExpr(id) + "'Access);")
		return
	}
	args := make([]string, 0, len(argExprs))
	for _, a := range argExprs {
		args = append(args, e.emitExpr(a))
	}
	if len(args) == 0 {
		e.println(recv + "." + member + ";")
	} else {
		e.println(recv + "." + member + " (" + strings.Join(args, ", ") + ");")
	}
}

// isFileFunction reports whether name is a top-level func() (no
// receiver, parameters or results) of the file being emitted — the
// only shape whose 'Access matches Do_K's access-to-procedure.
func (e *emitter) isFileFunction(name string) bool {
	for _, d := range e.file.Decls {
		if fn, ok := d.(*ir.Function); ok && fn.Receiver == nil &&
			fn.Name == name && len(fn.Params) == 0 && len(fn.Results) == 0 {
			return true
		}
	}
	return false
}

// isFmtPrintln reports whether x is the `fmt.Println` selector. The
// call is intercepted in statement position by emitCallStmt so a
// multi-argument `fmt.Println(a, b, …)` lowers to a space-separated run
// of Print calls rather than a single (ill-typed) Println call.
func isFmtPrintln(x ir.Expr) bool {
	s, ok := x.(*ir.Selector)
	if !ok {
		return false
	}
	id, ok := s.X.(*ir.Ident)
	return ok && id.Name == "fmt" && s.Sel == "Println"
}

// coreIO is the runtime unit fmt.Println lowers to. Its calls are
// emitted fully qualified: a Go function or bound literal named `print`
// or `new_line` lowers to an Ada subprogram Print / New_Line that would
// otherwise hide (or, for a matching profile, capture) the runtime's.
const coreIO = "Gada.Core.IO"

// emitFmtPrintln lowers `fmt.Println(a, b, …)` to Go's variadic-Println
// shape: each operand rendered via Gada.Core.IO.Print, a single space
// between consecutive operands, and a terminating New_Line. Ada's
// overload resolution selects Print (String) vs Print (Integer) from
// each rendered operand's type, so emit stays type-agnostic here; an
// operand of an as-yet-unsupported scalar type surfaces as a gprbuild
// overload error (Float/Bool faithful rendering is Phase 4 work). The
// zero-argument form `fmt.Println()` emits just New_Line.
func (e *emitter) emitFmtPrintln(c *ir.Call) {
	args := e.forwardedArgs(c.Args)
	// Go evaluates every operand before printing any: when an operand
	// after the first can raise (a call, an index, a division, ...),
	// render them all to strings first, so one that panics leaves
	// nothing half-printed.
	for i, a := range args {
		if i > 0 && exprAny(a, e.mayRaise) {
			e.emitFmtPrintlnEvaluated(args)
			return
		}
	}
	for i, a := range args {
		if i > 0 {
			e.println(coreIO + `.Print (" ");`)
		}
		if e.isAnyExpr(a) {
			// An `any` prints as Go's %v.
			e.println(coreIO + ".Print (" + anyPkg + ".Image (" + e.emitExpr(a) + "));")
			continue
		}
		if e.isErrorExpr(a) {
			// So does an error: "<nil>" or its Error() text.
			e.println(coreIO + ".Print (Gada.Std.Errors.Image (" + e.emitExpr(a) + "));")
			continue
		}
		// Print is overloaded per integer kind: an untyped integer
		// constant is Go's default int, qualified so it resolves.
		e.println(coreIO + ".Print (" + e.typedOperand(a, nil) + ");")
	}
	e.println(coreIO + ".New_Line;")
}

// isErrorExpr reports whether x is a Go error value: a local or package
// var of type error, or a call returning one.
func (e *emitter) isErrorExpr(x ir.Expr) bool {
	switch x := x.(type) {
	case *ir.Ident:
		t, ok := e.localTypes[x.Name]
		if !ok {
			t = e.globalTypes[x.Name]
		}
		_, isErr := t.(*ir.ErrorType)
		return isErr
	case *ir.Call:
		if len(x.ResultTypes) == 1 {
			_, isErr := x.ResultTypes[0].(*ir.ErrorType)
			return isErr
		}
	}
	return false
}

// emitFmtPrintlnEvaluated is fmt.Println whose operands are rendered to
// strings (Gada.Core.IO.Image, or an `any`'s Image) before any is
// printed.
func (e *emitter) emitFmtPrintlnEvaluated(args []ir.Expr) {
	e.println("declare")
	e.indent++
	for i, a := range args {
		v := "Gada.Core.IO.Image (" + e.typedOperand(a, nil) + ")"
		if e.isAnyExpr(a) {
			v = anyPkg + ".Image (" + e.emitExpr(a) + ")"
		} else if e.isErrorExpr(a) {
			v = "Gada.Std.Errors.Image (" + e.emitExpr(a) + ")"
		}
		e.println(fmt.Sprintf("Gada_Arg_%d : constant String := %s;", i+1, v))
	}
	e.indent--
	e.println("begin")
	e.indent++
	for i := range args {
		if i > 0 {
			e.println(coreIO + `.Print (" ");`)
		}
		e.println(fmt.Sprintf(coreIO+".Print (Gada_Arg_%d);", i+1))
	}
	e.println(coreIO + ".New_Line;")
	e.indent--
	e.println("end;")
}

// emitExprStmt renders Go's bare expression-statement (e.g. a stray
// `-x` line) as Ada `null;`. Ada does not allow expression-position
// statements, and Go's `gc` would reject these too — but the corpus
// includes one to exercise the IR path, so we accept it lossily.
func (e *emitter) emitExprStmt(s *ir.ExprStmt) {
	switch x := s.X.(type) {
	case *ir.Call:
		e.emitCallStmt(x)
	case *ir.BuiltinCall:
		e.emitBuiltinStmt(x)
	case *ir.ChanRecv:
		// Bare `<-c` statement: a real receive with the value
		// discarded (Go blocks until a value arrives or the channel
		// closes). Previously this emitted `null;` — a silent
		// miscompile.
		pkg, ok := e.chanPkgForExpr(x.Chan)
		if !ok {
			e.fail(fmt.Errorf("emit: <-c statement on unresolvable chan operand"))
			return
		}
		tName, ok := e.chanAdaElemNameOfExpr(x.Chan)
		if !ok {
			e.fail(fmt.Errorf("emit: <-c statement: unknown element type"))
			return
		}
		e.println("declare")
		e.indent++
		e.println("Gada_V : " + tName + ";")
		e.println("Gada_OK : Boolean;")
		e.println("begin")
		e.indent++
		e.println(pkg + ".Receive (" + e.emitExpr(x.Chan) + ", Gada_V, Gada_OK);")
		e.indent--
		e.println("end;")
		e.indent--
	default:
		// Other expression statements (e.g. blank-ish `_ = x`) keep
		// the historical no-op lowering.
		e.println("null;")
	}
}

// --- expressions ----------------------------------------------------------

func (e *emitter) emitExpr(x ir.Expr) string {
	if e.err != nil {
		return ""
	}
	switch x := x.(type) {
	case *ir.Ident:
		name := adaIdent(x.Name)
		if e.unboundedStrings[x.Name] {
			return "Ada.Strings.Unbounded.To_String (" + name + ")"
		}
		return name
	case *ir.Lit:
		return e.emitLit(x)
	case *ir.BinOp:
		return e.emitBinOp(x)
	case *ir.UnaryOp:
		return e.emitUnaryOp(x)
	case *ir.Convert:
		return e.emitConvert(x)
	case *ir.Selector:
		return e.emitSelector(x)
	case *ir.SliceLit:
		return e.emitSliceLit(x)
	case *ir.MapLit:
		return e.emitMapLit(x)
	case *ir.StructLit:
		return e.emitStructLit(x)
	case *ir.MakeChan:
		return e.emitMakeChan(x)
	case *ir.MakeSlice:
		return e.emitMakeSlice(x)
	case *ir.TypeAssert:
		return e.emitTypeAssert(x)
	case *ir.IndexExpr:
		return e.emitIndexExpr(x)
	case *ir.SliceExpr:
		return e.emitSliceExpr(x)
	case *ir.BuiltinCall:
		return e.emitBuiltinCall(x)
	case *ir.Call:
		// A hoisted forwarded multi-value call renders as its temps
		// (multi.go); one that was not hoisted has no Ada form.
		if s, ok := e.renderForward(x); ok {
			return s
		}
		if len(x.ResultTypes) > 1 {
			e.fail(fmt.Errorf("emit: a multi-value call is usable only as an assignment source, a return operand, a statement, or the whole argument list of a call in a statement head (not in a loop condition)"))
			return ""
		}
		// err.Error() on a Go error value: the dispatching Message
		// primitive (a nil error dereferences null: Go's nil-pointer
		// panic).
		if sel, ok := x.Fun.(*ir.Selector); ok && sel.Sel == "Error" &&
			len(x.Args) == 0 && e.isErrorExpr(sel.X) {
			return "Gada.Std.Errors.Message (" + e.emitExpr(sel.X) + ".all)"
		}
		// Phase 8 wave 4: method call on a wave-4 crypto value
		// (`mac.Write(msg)`, `gcm.Seal(...)`) lowers to the prefix
		// call on the port package.
		if s, ok := e.cryptoMethodCall(x); ok {
			return s
		}
		// Phase 5 wave 1: stdlib package call in expression position
		// (`words := strings.Fields(s)`). emitSelector maps the
		// pkg.Member prefix to the Gada.Std.* qualified name.
		return e.emitCallExpr(x)
	case *ir.FuncLit:
		return e.emitLitRef(x)
	case *ir.ChanRecv:
		// Receive is a procedure with an `out` Value parameter, not a
		// function — there is no expression form to splice in here.
		// The supported lowering is `v := <-c` (sub-item d), handled
		// at emitVarDecl. Anything else (function args, BinOp operands,
		// etc.) lands here; surface the constraint loudly so the
		// failure axis points at the right widening.
		e.fail(fmt.Errorf("emit: <-c at expression position not supported in Phase 3 (only `v := <-c` head-of-body define is)"))
		return ""
	case *ir.ZeroVal:
		// No expression form; only a define-RHS is valid (handled by
		// emitVarDecl). Anywhere else is malformed IR — fail loudly.
		e.fail(fmt.Errorf("emit: ZeroVal in expression position (only a sole define-RHS is valid)"))
		return ""
	}
	e.fail(fmt.Errorf("emit: unsupported expr %T", x))
	return ""
}

// emitSliceLit dispatches `[]T{e1, e2, …}` to
// `Slices_Of_<T>.From_Array ([e1, e2, …])` (or `.Empty` if Elems is
// empty — the runtime exposes a zero-cap singleton).
func (e *emitter) emitSliceLit(s *ir.SliceLit) string {
	pkg, err := slicePkgFor(s.Elem)
	if err != nil {
		e.fail(err)
		return ""
	}
	if len(s.Elems) == 0 {
		return pkg + ".Empty"
	}
	// Vector-backed element types ([]string, []byte) have no
	// From_Array; build them via strings.Split / bytes.To_Bytes.
	switch s.Elem.(type) {
	case *ir.StringType, *ir.ByteType:
		e.fail(fmt.Errorf("emit: composite literal of []string/[]byte not supported (vectors have no From_Array); build via strings.Split/bytes.To_Bytes"))
		return ""
	}
	parts := make([]string, 0, len(s.Elems))
	for _, el := range s.Elems {
		parts = append(parts, e.emitExpr(el))
	}
	return pkg + ".From_Array ([" + strings.Join(parts, ", ") + "])"
}

// emitMakeChan dispatches `make (chan T, N)` to
// `Channels_Of_<T>.Make (N)` and `make (chan T)` (Capacity nil) to
// `Channels_Of_<T>.Make (1)` per the runtime's documented
// behavioural approximation for unbuffered channels (see
// `runtime/src/gada-async-channels-bounded.ads` § Make rationale).
// emitMakeSlice lowers `make ([]T, N)` — Phase 7 supports the
// `make ([]byte, N)` read-buffer shape as `Gada.Std.Bytes.New_Bytes (N)`
// (and `make ([]byte)` as the empty vector).
func (e *emitter) emitMakeSlice(x *ir.MakeSlice) string {
	if _, isByte := x.Elem.(*ir.ByteType); !isByte {
		e.fail(fmt.Errorf("emit: make ([]T, N) supports only []byte in Phase 7, got elem %s", x.Elem.NodeKind()))
		return ""
	}
	if x.Len == nil {
		return "Gada.Std.Bytes.Byte_Vectors.Empty_Vector"
	}
	return "Gada.Std.Bytes.New_Bytes (" + rtInt(e.emitExpr(x.Len)) + ")"
}

func (e *emitter) emitMakeChan(m *ir.MakeChan) string {
	pkg, err := e.chanPkgForT(m.Elem)
	if err != nil {
		e.fail(err)
		return ""
	}
	if m.Capacity == nil {
		return pkg + ".Make (1)"
	}
	return pkg + ".Make (" + rtInt(e.emitExpr(m.Capacity)) + ")"
}

// emitIndexExpr dispatches `s[i]` (slice) to
// `Slices_Of_<T>.Element (S, I + 1)` and `m[k]` (map) to
// `Maps_Of_<K>_To_<V>.Get (M, K)`. The slice path translates Go's
// 0-based index to Ada's 1-based via a `+ 1` that GNAT folds to a
// literal at -O2 for constants. The map path is index-equivalent —
// no offset — and returns Default_Value if K is absent (Go zero-
// value semantics).
func (e *emitter) emitIndexExpr(ix *ir.IndexExpr) string {
	if pkg, ok := e.slicePkgForExpr(ix.X); ok {
		x := e.emitExpr(ix.X)
		idx := e.emitExpr(ix.Index)
		expr := pkg + ".Element (" + x + ", " + rtIndex(idx) + ")"
		// []string elements are Unbounded_String on the Ada side;
		// Go code sees them as plain String.
		if elem, ok := e.sliceElemForExpr(ix.X); ok {
			if _, isStr := elem.(*ir.StringType); isStr {
				expr = "Ada.Strings.Unbounded.To_String (" + expr + ")"
			}
		}
		return expr
	}
	if pkg, ok := e.mapPkgForExpr(ix.X); ok {
		x := e.emitExpr(ix.X)
		idx := e.emitExpr(ix.Index)
		return pkg + ".Get (" + x + ", " + idx + ")"
	}
	e.fail(fmt.Errorf("emit: cannot determine slice/map instantiation for index expr (Phase 2 supports only Ident-of-known-slice-or-map-type)"))
	return ""
}

// emitMapLit dispatches `map[K]V{k1: v1, k2: v2}` to
// `Maps_Of_<K>_To_<V>.From_Pairs ([(K => k1, V => v1), ...])` and
// the empty-literal form `map[K]V{}` to `Maps_Of_<K>_To_<V>.Make_Map`.
// Make_Map keeps capacity at 0 (deferred allocation) so an empty map
// stays heap-clean until a first insert; From_Pairs pre-sizes to
// Items'Length, saving rehashes on bulk init.
func (e *emitter) emitMapLit(m *ir.MapLit) string {
	pkg, err := mapPkgFor(&ir.MapType{Key: m.Key, Value: m.Value})
	if err != nil {
		e.fail(err)
		return ""
	}
	if len(m.Entries) == 0 {
		return pkg + ".Make_Map"
	}
	parts := make([]string, 0, len(m.Entries))
	for _, ent := range m.Entries {
		parts = append(parts,
			"(K => "+e.emitExpr(ent.Key)+", V => "+e.emitExpr(ent.Value)+")")
	}
	return pkg + ".From_Pairs ([" + strings.Join(parts, ", ") + "])"
}

// emitStructLit renders a Go struct composite literal as a qualified
// Ada record aggregate: `Point{X: 1, Y: 2}` -> `Point'(X => 1, Y => 2)`
// (keyed), `Point{1, 2}` -> `Point'(1, 2)` (positional), and an empty
// `Empty{}` -> `Empty'(null record)` (the aggregate mirror of the
// `is null record` type emitted for a fieldless struct). The `'`
// qualification pins the type so the aggregate resolves in any
// expression position, not just assignments where context supplies it.
//
// Ada record aggregates are stricter than Go composite literals, so the
// emitter consults the declared field set (structByName) to stay
// correct-or-loud rather than emit invalid Ada silently:
//
//   - A value for *every* component is mandatory (RM 4.3.1), so a
//     zero-value `Point{}` or a partial `Point{X: 1}` fills the omitted
//     components with each field's Go zero value in declared order
//     (item 5a-iii): `Point{X: 1}` -> `Point'(X => 1, Y => 0)`. Only
//     int/bool/float64 fields have a synthesisable zero (see
//     zeroValueFor); a string/slice/map/chan field is not a valid record
//     component yet, so emitStructTypes rejects such a struct at its
//     declaration, before any literal reaches here.
//   - A *one-component* positional aggregate is not expressible: Ada
//     parses `Point'(5)` as a qualified expression (the value 5 cast to
//     type Point), a type error. A single positional field is therefore
//     emitted in named form `Point'(N => 5)`, resolving the name from
//     the sole declared field.
//   - A composite literal on a *non-struct* named type (`type Ints
//     []int; Ints{1, 2}`) has no record to aggregate against; without
//     *types.Info the translator cannot tell it from a struct, so the
//     mismatch surfaces here as a loud emit failure rather than an
//     aggregate against a type gprbuild never declared as a record.
func (e *emitter) emitStructLit(s *ir.StructLit) string {
	st, ok := e.structByName[s.TypeName]
	if !ok {
		e.fail(fmt.Errorf("emit: composite literal on non-struct or undeclared type %q (struct literals require a struct TypeDecl in the same file)", s.TypeName))
		return ""
	}
	name := adaIdent(s.TypeName)

	// A genuinely fieldless struct (`type Empty struct{}`): the only
	// legal literal is `Empty{}`, which mirrors the `is null record`
	// type.
	if len(st.Fields) == 0 {
		return name + "'(null record)"
	}

	// A positional literal must give every field (Go forbids a partial
	// positional literal), so no fill is possible or needed. An empty
	// `Config{}` carries no fields and routes to the keyed-fill path
	// below (every component takes its zero value).
	if len(s.Fields) > 0 && s.Fields[0].Name == "" {
		return e.emitPositionalStructLit(name, st, s)
	}

	// Keyed (or empty `Point{}`) literal: fill every declared component
	// in declared order — a provided value where the literal names the
	// field, its Go zero value otherwise (item 5a-iii). Ada requires a
	// value for every component; Go leaves omitted fields at zero.
	provided := make(map[string]ir.Expr, len(s.Fields))
	for _, f := range s.Fields {
		provided[f.Name] = f.Value
	}
	parts := make([]string, 0, len(st.Fields))
	for _, decl := range st.Fields {
		var val string
		if v, ok := provided[decl.Name]; ok {
			val = e.emitExpr(v)
		} else {
			z, err := zeroValueFor(decl.Type)
			if err != nil {
				e.fail(fmt.Errorf("emit: cannot fill omitted field %q of %s: %w", decl.Name, name, err))
				return ""
			}
			val = z
		}
		parts = append(parts, adaIdent(decl.Name)+" => "+val)
	}
	return name + "'(" + strings.Join(parts, ", ") + ")"
}

// emitPositionalStructLit renders a complete positional struct literal.
// A single positional field must use named notation to avoid the
// qualified-expression ambiguity (`Tick'(7)` parses as a qualified
// expression, not a one-component aggregate); resolve its name from the
// sole declared field. Two-plus fields emit as a positional aggregate.
func (e *emitter) emitPositionalStructLit(name string, st *ir.StructType, s *ir.StructLit) string {
	if len(s.Fields) != len(st.Fields) {
		e.fail(fmt.Errorf("emit: positional struct literal %s{…} gives %d of %d fields (Go forbids a partial positional literal)", name, len(s.Fields), len(st.Fields)))
		return ""
	}
	if len(s.Fields) == 1 {
		return name + "'(" + adaIdent(st.Fields[0].Name) + " => " + e.emitExpr(s.Fields[0].Value) + ")"
	}
	parts := make([]string, 0, len(s.Fields))
	for _, f := range s.Fields {
		parts = append(parts, e.emitExpr(f.Value))
	}
	return name + "'(" + strings.Join(parts, ", ") + ")"
}

// zeroValueFor returns the Ada rendering of a Go field's zero value, so
// emitStructLit can fill components omitted from a struct literal. Go
// zeroes are explicit (a scalar 0/False/0.0), not Ada's `<>`
// default-init — the box would leave a scalar uninitialised, not zero.
// The literal itself comes from zeroLiteralOf (shared with the channel
// Default_Element and single-result paths); zeroValueFor adds the
// scalar gate, so it accepts exactly the field types validStructFieldType
// admits as record components. Anything else — string (unconstrained
// component), slice/map/chan (un-instantiated package) — is rejected
// loudly: emitStructTypes rejects such a field before any literal
// reaches here, so this is the matching guard on the fill path.
func zeroValueFor(t ir.Type) (string, error) {
	switch t.(type) {
	case *ir.IntType, *ir.BoolType, *ir.Float64Type:
		return zeroLiteralOf(t), nil
	}
	return "", fmt.Errorf("emit: no zero value for struct field %w", validStructFieldType(t))
}

// typeAssertTarget validates a type assertion's target and operand,
// returning the Ada name of the concrete struct type being asserted to
// plus its declaration. Shared by the single-value form (emitTypeAssert),
// the comma-ok form (emitTypeAssertDecl), and each typed arm of a type
// switch (emitTypeSwitch) so all three enforce one rule set. Only a
// concrete struct target is a valid Ada view conversion of a
// class-wide operand: an interface target (`x.(I)` — a
// does-it-implement check, not a down-conversion), and scalar/builtin
// targets (`x.(int)`, `x.(Celsius)` — `Integer (X)` on a class-wide
// operand is not a legal conversion) need different machinery and ride
// later items; they are rejected loudly rather than emit invalid Ada.
// A method-less interface operand is valid Go — every type satisfies
// it — but no concrete type *derives* an empty interface (5b), so the
// operand's class-wide view contains no struct and `T (X)` is an
// illegal Ada conversion; that shape is rejected when the operand's
// static type (known for an identifier via localTypes) is such an
// interface.
func (e *emitter) typeAssertTarget(x ir.Expr, t ir.Type) (string, *ir.StructType, error) {
	nt, ok := t.(*ir.NamedType)
	if !ok {
		return "", nil, fmt.Errorf("emit: type assertion to a non-named type is not supported yet (item 6a covers a concrete struct target)")
	}
	st, isStruct := e.structByName[nt.Name]
	if !isStruct {
		return "", nil, fmt.Errorf("emit: type assertion x.(%s): only a concrete struct target is supported yet (item 6a); interface, named-scalar, and builtin targets ride later items", nt.Name)
	}
	if id, ok := x.(*ir.Ident); ok {
		if ot, ok := e.localTypes[id.Name].(*ir.NamedType); ok && e.emptyInterfaceNames[ot.Name] {
			return "", nil, fmt.Errorf("emit: type assertion x.(%s) on a method-less interface (%s) operand has no legal Ada conversion (no concrete type derives an empty interface); not supported yet", nt.Name, ot.Name)
		}
	}
	return adaIdent(nt.Name), st, nil
}

// emitTypeAssert renders a single Go type assertion `x.(T)` as the Ada
// view conversion `T (X)`. Converting a class-wide operand to a specific
// type in its class checks the tag (RM 4.6) and raises Constraint_Error
// on a mismatch — Go instead panics, so the raised exception is the
// runtime approximation (a faithful Gada.Core panic rides a later item).
// The comma-ok form `v, ok := x.(T)` (CommaOK) has no expression value —
// it lowers to a membership test plus a guarded conversion at statement
// position via emitTypeAssertDecl/emitTypeAssertBlock (item 6b), so it
// must not reach here.
func (e *emitter) emitTypeAssert(a *ir.TypeAssert) string {
	if a.CommaOK {
		e.fail(fmt.Errorf("emit: comma-ok type assertion `v, ok := x.(T)` has no expression value; it lowers at statement position (item 6b) and must not reach emitExpr"))
		return ""
	}
	if e.isAnyExpr(a.X) {
		return e.emitAnyAssert(a)
	}
	name, _, err := e.typeAssertTarget(a.X, a.Type)
	if err != nil {
		e.fail(err)
		return ""
	}
	return name + " (" + e.emitExpr(a.X) + ")"
}

// emitSliceExpr dispatches `s[lo:hi]` (and the elided forms) to
// `Slices_Of_<T>.Slice_Of (S, Low + 1, High + 1)`. Missing Low →
// constant 1; missing High → `Slices_Of_<T>.Len (S) + 1` (the
// "one past end" sentinel the runtime accepts).
func (e *emitter) emitSliceExpr(s *ir.SliceExpr) string {
	pkg, ok := e.slicePkgForExpr(s.X)
	if !ok {
		e.fail(fmt.Errorf("emit: cannot determine slice instantiation for slice expr (Phase 2 supports only Ident-of-known-slice-type)"))
		return ""
	}
	x := e.emitExpr(s.X)
	// `s[:]` (both bounds omitted) on a vector-backed []byte / []string
	// port is just the vector itself (a copy) — Ada.Containers.Vectors
	// has no Slice_Of. The Slices_Of_* generic keeps its Slice_Of form.
	if s.Low == nil && s.High == nil &&
		(pkg == "Gada.Std.Bytes.Byte_Vectors" ||
			pkg == "Gada.Std.Strings.String_Vectors") {
		return x
	}
	var lo, hi string
	if s.Low != nil {
		lo = rtIndex(e.emitExpr(s.Low))
	} else {
		lo = "1"
	}
	if s.High != nil {
		hi = rtIndex(e.emitExpr(s.High))
	} else {
		hi = pkg + ".Len (" + x + ") + 1"
	}
	return pkg + ".Slice_Of (" + x + ", " + lo + ", " + hi + ")"
}

// emitBuiltinCall dispatches the closed Phase 2 set of Go predeclared
// functions to their Slices_Of_<T> / Maps_Of_<K>_To_<V> equivalents.
// `len` is polymorphic between slice and map; the dispatch peeks at
// the first arg's resolved type to decide.
func (e *emitter) emitBuiltinCall(b *ir.BuiltinCall) string {
	switch b.Name {
	case "append", "cap":
		return e.emitSliceBuiltin(b)
	case "len":
		if len(b.Args) == 1 {
			if _, ok := e.mapPkgForExpr(b.Args[0]); ok {
				return e.emitMapBuiltin(b)
			}
			// len(os.Args): os.Args is Gada.Std.OS.Args, a String_Slice.
			if sel, ok := b.Args[0].(*ir.Selector); ok {
				if id, ok := sel.X.(*ir.Ident); ok && id.Name == "os" &&
					sel.Sel == "Args" {
					if _, ok := e.stdlibImports["os"]; ok {
						return adaInt + " (Gada.Std.Strings.String_Vectors." +
							"Length (Gada.Std.OS.Args))"
					}
				}
			}
		}
		return e.emitSliceBuiltin(b)
	case "delete":
		return e.emitMapBuiltin(b)
	case "bytes":
		// []byte(x) conversion: only []byte(string) is supported
		// (→ Gada.Std.Bytes.To_Bytes).
		if len(b.Args) != 1 {
			e.fail(fmt.Errorf("emit: []byte() takes exactly 1 arg, got %d", len(b.Args)))
			return ""
		}
		return "Gada.Std.Bytes.To_Bytes (" + e.emitExpr(b.Args[0]) + ")"
	case "string":
		// string(x) conversion. Only string([]byte) is supported
		// (→ Gada.Std.Bytes.To_String); other conversions ride a
		// later item.
		if len(b.Args) != 1 {
			e.fail(fmt.Errorf("emit: string() takes exactly 1 arg, got %d", len(b.Args)))
			return ""
		}
		if elem, ok := e.sliceElemForExpr(b.Args[0]); ok {
			if _, isByte := elem.(*ir.ByteType); isByte {
				return "Gada.Std.Bytes.To_String (" + e.emitExpr(b.Args[0]) + ")"
			}
		}
		// Phase 7: string(resp.Body) / string(r.Body) — the http port's
		// Request/Response Body_K component is a Byte_Slice.
		if sel, ok := b.Args[0].(*ir.Selector); ok && sel.Sel == "Body" {
			if id, ok := sel.X.(*ir.Ident); ok {
				if pt, ok := e.localTypes[id.Name].(*ir.PointerType); ok {
					if nt, ok := pt.Elem.(*ir.NamedType); ok &&
						(nt.Name == "Response" || nt.Name == "Request") {
						return "Gada.Std.Bytes.To_String (" +
							e.emitExpr(b.Args[0]) + ")"
					}
				}
			}
		}
		e.fail(fmt.Errorf("emit: string(x) conversion supported only for []byte, got %T", b.Args[0]))
		return ""
	case "recover":
		if len(b.Args) != 0 {
			e.fail(fmt.Errorf("emit: recover takes no args, got %d", len(b.Args)))
			return ""
		}
		return e.emitRecoverExpr()
	case "panic":
		// panic in expression position is rare in Go (e.g. inside a `||`
		// for short-circuit termination) and Phase 2 does not support
		// it. Phase 4's Any-payload lift will reconsider.
		e.fail(fmt.Errorf("emit: panic in expression position not supported in Phase 2"))
		return ""
	}
	e.fail(fmt.Errorf("emit: builtin %q not supported in Phase 2", b.Name))
	return ""
}

// emitMapBuiltin dispatches `len(m)` and `delete(m, k)`. `delete`
// also has a statement-position emit path in emitMapBuiltinStmt so
// the side-effecting semicolon-terminated form lands correctly when
// it appears inside a statement context (the IR carries it as a
// stmt-position BuiltinCall).
func (e *emitter) emitMapBuiltin(b *ir.BuiltinCall) string {
	if len(b.Args) < 1 {
		e.fail(fmt.Errorf("emit: builtin %q requires at least 1 arg", b.Name))
		return ""
	}
	pkg, ok := e.mapPkgForExpr(b.Args[0])
	if !ok {
		e.fail(fmt.Errorf("emit: cannot determine map instantiation for %q (Phase 2 supports only Ident-of-known-map-type as the first arg)", b.Name))
		return ""
	}
	switch b.Name {
	case "len":
		// emitBuiltinCall guarantees arity==1 before routing here, so
		// no second arity check is needed.
		return adaInt + " (" + pkg + ".Length (" + e.emitExpr(b.Args[0]) + "))"
	case "delete":
		if len(b.Args) != 2 {
			e.fail(fmt.Errorf("emit: delete takes exactly 2 args, got %d", len(b.Args)))
			return ""
		}
		// Expression-position rendering. Statement position calls
		// emitBuiltinStmt above, which adds the semicolon.
		return pkg + ".Delete (" + e.emitExpr(b.Args[0]) + ", " + e.emitExpr(b.Args[1]) + ")"
	}
	// Unreachable: emitBuiltinCall only routes "len" or "delete" here.
	// If a future caller widens the dispatch, the missing case shows up
	// here as an explicit failure rather than silent miscoding.
	e.fail(fmt.Errorf("emit: internal — emitMapBuiltin called with %q", b.Name))
	return ""
}

func (e *emitter) emitSliceBuiltin(b *ir.BuiltinCall) string {
	if len(b.Args) < 1 {
		e.fail(fmt.Errorf("emit: builtin %q requires at least 1 arg", b.Name))
		return ""
	}
	pkg, ok := e.slicePkgForExpr(b.Args[0])
	if !ok {
		e.fail(fmt.Errorf("emit: cannot determine slice instantiation for %q (Phase 2 supports only Ident-of-known-slice-type as the first arg)", b.Name))
		return ""
	}
	// Vector-backed slices ([]string, []byte) have no Len/Cap/Append
	// functionals — Ada.Containers.Vectors' Length returns Count_Type
	// and its Append is a procedure, not a function.
	isVector := false
	if elem, ok := e.sliceElemForExpr(b.Args[0]); ok {
		switch elem.(type) {
		case *ir.StringType, *ir.ByteType:
			isVector = true
		}
	}
	switch b.Name {
	case "len":
		if len(b.Args) != 1 {
			e.fail(fmt.Errorf("emit: len takes exactly 1 arg, got %d", len(b.Args)))
			return ""
		}
		if isVector {
			return adaInt + " (" + pkg + ".Length (" + e.emitExpr(b.Args[0]) + "))"
		}
		return adaInt + " (" + pkg + ".Len (" + e.emitExpr(b.Args[0]) + "))"
	case "cap":
		if isVector {
			e.fail(fmt.Errorf("emit: cap on a []string/[]byte vector is not supported (vectors have no capacity concept)"))
			return ""
		}
		if len(b.Args) != 1 {
			e.fail(fmt.Errorf("emit: cap takes exactly 1 arg, got %d", len(b.Args)))
			return ""
		}
		return adaInt + " (" + pkg + ".Cap (" + e.emitExpr(b.Args[0]) + "))"
	case "append":
		if isVector {
			e.fail(fmt.Errorf("emit: append on a []string/[]byte vector is not supported in expression position (Vectors.Append is a procedure); assign via a helper that returns the vector"))
			return ""
		}
		if len(b.Args) != 2 {
			e.fail(fmt.Errorf("emit: append-of-N values not supported in Phase 2 (got %d args)", len(b.Args)))
			return ""
		}
		return pkg + ".Append (" + e.emitExpr(b.Args[0]) + ", " + e.emitExpr(b.Args[1]) + ")"
	}
	e.fail(fmt.Errorf("emit: internal — emitSliceBuiltin called with %q", b.Name))
	return ""
}

// slicePkgForExpr returns the Slices_Of_<T> prefix for x when x is
// known to evaluate to a slice; ok=false otherwise. Phase 2 resolves
// only bare identifiers (looked up in localTypes); other expression
// shapes need *types.Info plumbing that lands in a later phase.
func (e *emitter) slicePkgForExpr(x ir.Expr) (string, bool) {
	id, ok := x.(*ir.Ident)
	if !ok {
		return "", false
	}
	t, ok := e.localTypes[id.Name]
	if !ok {
		return "", false
	}
	st, ok := t.(*ir.SliceType)
	if !ok {
		return "", false
	}
	pkg, err := slicePkgFor(st.Elem)
	if err != nil {
		return "", false
	}
	return pkg, true
}

// sliceElemForExpr returns the element type of x when x is a known
// slice, so call sites can wrap/unwarp elements at the String /
// Unbounded_String boundary ([]string case). ok=false otherwise.
func (e *emitter) sliceElemForExpr(x ir.Expr) (ir.Type, bool) {
	id, ok := x.(*ir.Ident)
	if !ok {
		return nil, false
	}
	t, ok := e.localTypes[id.Name]
	if !ok {
		return nil, false
	}
	st, ok := t.(*ir.SliceType)
	if !ok {
		return nil, false
	}
	return st.Elem, true
}

// chanPkgForExpr returns the Channels_Of_<T> prefix for x when x is
// known to evaluate to a chan; ok=false otherwise. Same constraint as
// slicePkgForExpr / mapPkgForExpr: bare-ident-only resolution until
// the *types.Info plumbing arrives in a later phase. A non-Ident chan
// operand (selector, index expr, etc.) is the caller's signal to fail
// with a clear unsupported-shape error rather than silently lower to
// the wrong instantiation.
func (e *emitter) chanPkgForExpr(x ir.Expr) (string, bool) {
	id, ok := x.(*ir.Ident)
	if !ok {
		return "", false
	}
	if t, ok := e.localTypes[id.Name]; ok {
		if ct, ok := t.(*ir.ChanType); ok {
			pkg, err := e.chanPkgForT(ct.Elem)
			if err != nil {
				return "", false
			}
			return pkg, true
		}
		return "", false
	}
	// `c := make(chan T, …)` head defines land in chanIdentTypes (the
	// pre-walk), not localTypes.
	if elem, ok := e.chanIdentTypes[id.Name]; ok {
		pkg, err := e.chanPkgForT(elem)
		if err != nil {
			return "", false
		}
		return pkg, true
	}
	return "", false
}

// chanElemTypeOfExpr returns the element type of a chan-typed
// expression x. Same bare-Ident-only constraint as chanPkgForExpr —
// emitVarDecl uses this to render `V : <T>;` when lowering
// `v := <-c`, where T is the chan's element type (not the chan type
// itself). Returns nil + ok=false when the operand can't be resolved
// statically (the caller surfaces a clear error rather than silently
// emitting a malformed declaration).
func (e *emitter) chanElemTypeOfExpr(x ir.Expr) (ir.Type, bool) {
	id, ok := x.(*ir.Ident)
	if !ok {
		return nil, false
	}
	if t, ok := e.localTypes[id.Name]; ok {
		if ct, ok := t.(*ir.ChanType); ok {
			return ct.Elem, true
		}
		return nil, false
	}
	if elem, ok := e.chanIdentTypes[id.Name]; ok {
		return elem, true
	}
	return nil, false
}

// chanAdaElemNameOfExpr resolves the Ada-side element type name for a
// chan operand. `chan time.Time` rides Gada.Std.Time.Time_Channels, a
// Boolean-element channel (the tick payload is a dummy Boolean — see
// runtime COVERAGE notes), so its Ada element type is Boolean, not Time.
func (e *emitter) chanAdaElemNameOfExpr(x ir.Expr) (string, bool) {
	elem, ok := e.chanElemTypeOfExpr(x)
	if !ok {
		return "", false
	}
	if pkg, err := e.chanPkgForT(elem); err == nil &&
		pkg == "Gada.Std.Time.Time_Channels" {
		return "Boolean", true
	}
	t, err := e.typeName(elem)
	if err != nil {
		return "", false
	}
	return t, true
}

// emitChanSend lowers a `c <- v` SendStmt to `Channels_Of_T.Send (C, V);`.
// The chan operand must resolve to a `chan T` declared in scope; the
// emit-side rejection here is the second line of defence after
// translate's transSend (which lets non-chan-typed Ident operands
// through because translate doesn't have *types.Info wired yet — that
// arrives in a later phase).
// emitChanRecvBlock emits the body-side receive call for one queued
// pendingChanRecv entry. Two shapes:
//
//   - Single-value (sub-item d, OKName empty): wrap the call in an
//     inner `declare Discard_OK : Boolean; begin … end;` so the
//     throwaway OK is local to this site (multiple receives in one
//     function each get a fresh Discard_OK with no naming collision).
//
//   - Comma-ok (sub-item e, OKName non-empty): emit a single call
//     `Channels_Of_T.Receive (C, V, OK);` directly at body level —
//     OK was hoisted to the function's outer declarative region by
//     emitChanRecvDecl, so the user's `if ok { … }` after this point
//     sees the actual receive result.
//
// Pkg is the pre-resolved Channels_Of_<T> prefix stashed at queue
// time so the body emit is deterministic and free of error branches.
func (e *emitter) emitChanRecvBlock(pr pendingChanRecv) {
	c := e.emitExpr(pr.Chan)
	if pr.OKName != "" {
		e.println(pr.Pkg + ".Receive (" + c + ", " + adaIdent(pr.LHSName) + ", " + adaIdent(pr.OKName) + ");")
		return
	}
	e.println("declare")
	e.indent++
	e.println("Gada_Discard_OK : Boolean;")
	e.indent--
	e.println("begin")
	e.indent++
	e.println(pr.Pkg + ".Receive (" + c + ", " + adaIdent(pr.LHSName) + ", Gada_Discard_OK);")
	e.indent--
	e.println("end;")
}

// emitSelectStmt lowers a Go `select { … }` to a `declare … begin
// … end;` scope that builds a `Case_Array`, calls `Select_One`, and
// dispatches on the returned 1-based index via an Ada `case`
// statement. Sub-item (d) is the last piece of Phase 3's
// channel-emit work; the runtime's `Gada.Async.Selector` did the
// heavy lifting (see runtime/src/gada-async-selector.adb).
//
// v1 contract per the runtime spec:
//   - Single Element_Type per select. All non-Default cases must
//     reference chans of the same element type. Heterogeneous
//     selects require type-erasure (Phase 4).
//   - Recv-bound locals (Gada_V_<n>_<i>, Gada_OK_<n>_<i>) are heap-allocated
//     via `new T'(zero)` because the runtime's Element_Ptr /
//     Boolean_Ptr have library-level accessibility — `'Access` of
//     stack locals would not satisfy.
//   - Per-branch declare scope for Recv cases with bindings.
//     Cases without bindings (Send / Default / drain) emit their
//     body directly under `when N =>`.
//
// Degenerate all-Default selects (Go accepts these, though they
// are useless) skip the runtime entirely — emit lowers them to
// the default body inline since `Select_One` is unnecessary when
// no case can ever block.
func (e *emitter) emitSelectStmt(s *ir.SelectStmt) {
	e.openSwitch()
	defer e.closeLoop()
	if len(s.Cases) == 0 {
		// Empty `select {}` blocks forever: other goroutines keep
		// running, and main ends in Go's deadlock report once nothing
		// can make progress (it opts in to detection; emptySelect).
		e.println("Gada.Async.Scheduler.Block_Forever;")
		return
	}

	// All-Default degenerate: skip the runtime call entirely.
	nonDefault := 0
	for _, c := range s.Cases {
		if c.Kind != ir.SelectCaseDefault {
			nonDefault++
		}
	}
	if nonDefault == 0 {
		// Multiple defaults are a Go compile error; v1 emit picks
		// the first and emits its body inline. The Selector
		// runtime would raise on multi-Default Case_Arrays
		// regardless, so the choice here is moot for well-formed
		// inputs.
		for _, c := range s.Cases {
			if c.Kind == ir.SelectCaseDefault {
				e.emitStmtListOrNull(c.Body)
				return
			}
		}
	}

	// Single-Element_Type validation: every non-Default case's chan
	// operand must resolve to the same element-type base name.
	var elemType ir.Type
	var elemBase string
	for _, c := range s.Cases {
		if c.Kind == ir.SelectCaseDefault {
			continue
		}
		id, ok := c.Chan.(*ir.Ident)
		if !ok {
			e.fail(fmt.Errorf("emit: select case chan operand must be a bare identifier in Phase 3"))
			return
		}
		t, ok := e.chanIdentTypes[id.Name]
		if !ok {
			e.fail(fmt.Errorf("emit: select case references undeclared chan ident %q", id.Name))
			return
		}
		name, err := elemBaseName(t)
		if err != nil {
			e.fail(err)
			return
		}
		if elemBase == "" {
			elemType = t
			elemBase = name
		} else if name != elemBase {
			e.fail(fmt.Errorf("emit: heterogeneous select (mixed Element_Type %q and %q) not supported in Phase 3; Phase 4 widens via type-erasure", elemBase, name))
			return
		}
	}
	pkg := "Selectors_Of_" + elemBase
	chanPkg := "Channels_Of_" + elemBase
	tName, err := e.typeName(elemType)
	if err != nil {
		e.fail(err)
		return
	}
	zero := zeroLiteralOf(elemType)

	e.selectCounter++
	n := e.selectCounter
	selCases := fmt.Sprintf("Gada_Sel_Cases_%d", n)
	selIdx := fmt.Sprintf("Gada_Sel_Idx_%d", n)

	// Declarative region of the select's wrapping declare scope.
	e.println("declare")
	e.indent++
	// Heap-allocated out-pointers for Recv-bound cases. The two
	// bindings are independent: `v := <-c` binds V only, `v, ok
	// := <-c` binds both, `_, ok := <-c` binds Ok only (value
	// discarded). Drains (`<-c` with no LHS) and Send / Default
	// get null in the aggregate; no heap allocation needed for
	// them. Gating each pointer on its own LHS slot (rather than
	// piggy-backing OKLHS on ValueLHS) matches Go's tuple-
	// destructuring semantics — and avoids the bug PR #17's
	// review caught where `_, ok := <-c` lost the OK binding.
	for i, c := range s.Cases {
		if c.Kind != ir.SelectCaseRecv {
			continue
		}
		if c.ValueLHS != "" {
			e.println(fmt.Sprintf("%s : constant %s.Element_Ptr := new %s'(%s);",
				selRecvV(n, i+1), pkg, tName, zero))
		}
		if c.OKLHS != "" {
			e.println(fmt.Sprintf("%s : constant %s.Boolean_Ptr := new Boolean'(False);",
				selRecvOK(n, i+1), pkg))
		}
	}
	e.println(fmt.Sprintf("%s : %s.Case_Array (1 .. %d);", selCases, pkg, len(s.Cases)))
	e.println(fmt.Sprintf("%s : Positive;", selIdx))
	e.indent--

	// Body: populate the case array, call Select_One, dispatch.
	e.println("begin")
	e.indent++
	for i, c := range s.Cases {
		e.emitSelectCaseAssign(selCases, i+1, n, c, pkg, chanPkg, zero)
	}
	e.println(fmt.Sprintf("%s := %s.Select_One (%s);", selIdx, pkg, selCases))
	e.println(fmt.Sprintf("case %s is", selIdx))
	e.indent++
	for i, c := range s.Cases {
		e.println(fmt.Sprintf("when %d =>", i+1))
		e.indent++
		e.emitSelectCaseBody(c, n, i+1, tName)
		e.indent--
	}
	// Select_One's contract returns a fired index in 1 .. Cases'Length,
	// but Sel_Idx_<n> is Positive, so Ada requires the case to be
	// exhaustive. This arm is unreachable; it only covers the rest of
	// Positive — notably for a single-case select, where the lone
	// `when 1 =>` would otherwise leave 2 .. Positive'Last uncovered and
	// gprbuild would reject the case as non-exhaustive.
	e.println("when others =>")
	e.indent++
	e.println("null;")
	e.indent--
	e.indent--
	e.println("end case;")
	e.indent--
	e.println("end;")
}

// selRecvV and selRecvOK name the heap out-cells of receive case idx of
// select n. The declaration, the Case_Item aggregate and the branch's
// binding all spell the name through these, so they cannot drift apart.
func selRecvV(n, idx int) string  { return fmt.Sprintf("Gada_V_%d_%d", n, idx) }
func selRecvOK(n, idx int) string { return fmt.Sprintf("Gada_OK_%d_%d", n, idx) }

// emitSelectCaseAssign writes one positional-by-name Case_Item
// aggregate into Sel_Cases_<n>(idx). The five fields are always
// present in the same order; Kind-irrelevant fields take their
// zero-equivalent so the record is fully populated regardless of
// the case shape.
func (e *emitter) emitSelectCaseAssign(selCases string, idx, n int, c *ir.SelectCase, pkg, chanPkg, zero string) {
	prefix := fmt.Sprintf("%s (%d) := (", selCases, idx)
	switch c.Kind {
	case ir.SelectCaseSend:
		chExpr := e.emitExpr(c.Chan)
		vExpr := e.emitExpr(c.Value)
		e.println(prefix + "Kind             => " + pkg + ".Send_Op,")
		e.println("                Chan             => " + chExpr + ",")
		e.println("                Send_V           => " + vExpr + ",")
		e.println("                Recv_V_Out       => null,")
		e.println("                Recv_OK_Out      => null,")
		e.println("                Timeout_Duration => 0.0);")
	case ir.SelectCaseRecv:
		chExpr := e.emitExpr(c.Chan)
		recvV := "null"
		if c.ValueLHS != "" {
			recvV = selRecvV(n, idx)
		}
		recvOK := "null"
		if c.OKLHS != "" {
			recvOK = selRecvOK(n, idx)
		}
		e.println(prefix + "Kind             => " + pkg + ".Recv_Op,")
		e.println("                Chan             => " + chExpr + ",")
		e.println("                Send_V           => " + zero + ",")
		e.println("                Recv_V_Out       => " + recvV + ",")
		e.println("                Recv_OK_Out      => " + recvOK + ",")
		e.println("                Timeout_Duration => 0.0);")
	case ir.SelectCaseDefault:
		e.println(prefix + "Kind             => " + pkg + ".Default_Op,")
		e.println("                Chan             => " + chanPkg + ".No_Channel,")
		e.println("                Send_V           => " + zero + ",")
		e.println("                Recv_V_Out       => null,")
		e.println("                Recv_OK_Out      => null,")
		e.println("                Timeout_Duration => 0.0);")
	}
}

// emitSelectCaseBody writes the per-branch statements that run
// when Sel_Idx_<n> matches `idx`. Recv cases with bindings wrap
// the user body in a `declare V : T := Gada_V_<n>_<idx>.all; Ok :
// Boolean := Gada_OK_<n>_<idx>.all; begin … end;` block so the user's
// `v` / `ok` names are visible only inside their case branch (Ada
// `case` statements forbid declarations directly under `when N =>`,
// they need a declare scope).
func (e *emitter) emitSelectCaseBody(c *ir.SelectCase, n, idx int, tName string) {
	// Each LHS slot is independent. A Recv case with either V or
	// Ok (or both) needs a per-branch declare scope; a drain case
	// (neither bound) emits its body directly under `when N =>`.
	// `_, ok := <-c` is the case that exposed PR #17's bug —
	// gating the declare on `ValueLHS != ""` alone dropped the
	// Ok declaration. Gating on either-or restores the contract.
	hasBindings := c.Kind == ir.SelectCaseRecv && (c.ValueLHS != "" || c.OKLHS != "")
	if hasBindings {
		e.println("declare")
		e.indent++
		if c.ValueLHS != "" {
			e.println(adaIdent(c.ValueLHS) + " : " + tName + " := " + selRecvV(n, idx) + ".all;")
		}
		if c.OKLHS != "" {
			e.println(adaIdent(c.OKLHS) + " : Boolean := " + selRecvOK(n, idx) + ".all;")
		}
		e.indent--
		e.println("begin")
		e.indent++
	}
	e.emitStmtListOrNull(c.Body)
	if hasBindings {
		e.indent--
		e.println("end;")
	}
}

func (e *emitter) emitChanSend(s *ir.ChanSend) {
	pkg, ok := e.chanPkgForExpr(s.Chan)
	if !ok {
		e.fail(fmt.Errorf("emit: ChanSend on non-chan or non-ident operand not supported in Phase 3"))
		return
	}
	c := e.emitExpr(s.Chan)
	v := e.emitExpr(s.Value)
	e.println(pkg + ".Send (" + c + ", " + v + ");")
}

// mapPkgForExpr returns the Maps_Of_<K>_To_<V> prefix for x when x
// is known to evaluate to a map; ok=false otherwise. Same constraint
// as slicePkgForExpr: bare-ident-only resolution until type-info
// plumbing arrives.
func (e *emitter) mapPkgForExpr(x ir.Expr) (string, bool) {
	id, ok := x.(*ir.Ident)
	if !ok {
		return "", false
	}
	t, ok := e.localTypes[id.Name]
	if !ok {
		return "", false
	}
	mt, ok := t.(*ir.MapType)
	if !ok {
		return "", false
	}
	pkg, err := mapPkgFor(mt)
	if err != nil {
		return "", false
	}
	return pkg, true
}

func (e *emitter) emitLit(l *ir.Lit) string {
	switch l.Kind {
	case ir.LitInt:
		// Go spells integers in decimal, hex (0x), octal (0o / 0),
		// binary (0b), with `_` separators; Ada's based literals differ
		// (16#FF#), so emit the decimal value.
		v, ok := new(big.Int).SetString(l.Value, 0)
		if !ok {
			e.fail(fmt.Errorf("emit: bad integer literal %s", l.Value))
			return l.Value
		}
		if m, ok := minIntLits[v.String()]; ok {
			return m
		}
		return parenNegative(v.String())
	case ir.LitFloat:
		// An inlined negative constant (`const Neg = -4`) would read
		// `X - -4`, which Ada rejects: parenthesise it.
		return parenNegative(l.Value)
	case ir.LitBool:
		if l.Value == "true" {
			return "True"
		}
		return "False"
	case ir.LitNil:
		return "null"
	case ir.LitString:
		unq, err := strconv.Unquote(l.Value)
		if err != nil {
			e.fail(fmt.Errorf("emit: bad string literal %s: %w", l.Value, err))
			return l.Value
		}
		for _, r := range unq {
			if r < 0x20 || r == 0x7F {
				e.fail(fmt.Errorf("emit: control characters in string literals are not supported in Phase 1"))
				return l.Value
			}
		}
		return `"` + strings.ReplaceAll(unq, `"`, `""`) + `"`
	}
	e.fail(fmt.Errorf("emit: unknown literal kind %q", l.Kind))
	return l.Value
}

// parenNegative wraps a negative numeric literal in parentheses: Ada
// requires them for a unary minus that follows a binary operator.
func parenNegative(lit string) string {
	if strings.HasPrefix(lit, "-") {
		return "(" + lit + ")"
	}
	return lit
}

func (e *emitter) emitBinOp(b *ir.BinOp) string {
	if e.isAnyComparison(b) {
		return e.emitAnyCompare(b)
	}
	if _, isByte := b.Type.(*ir.ByteType); isByte {
		return e.emitByteBinOp(b)
	}
	switch b.Op {
	case "<<", ">>":
		// ADR-0012 decision 4: one Shl/Shr overload per integer type,
		// the count a Natural (a negative count raises: Go panics).
		fn := "Shl"
		if b.Op == ">>" {
			fn = "Shr"
		}
		return intsUnit + "." + fn + " (" + e.typedOperand(b.X, b.Type) +
			", " + shiftCount(e.emitExpr(b.Y), b.CountType) + ")"
	case "&^":
		// `not` is overloaded for every integer kind in Gada.Core.Ints,
		// so a literal or negated-literal operand (`not (-8)`) is
		// ambiguous: qualify it with the expression's kind.
		y := e.emitBinOperand(b.Y)
		if it, ok := b.Type.(*ir.IntType); ok {
			y = intsUnit + "." + intsName(it) + "'(" + e.emitExpr(b.Y) + ")"
		}
		return e.emitBinOperand(b.X) + " and not " + y
	}
	op := translateBinOp(b.Op)
	if _, isStr := b.Type.(*ir.StringType); isStr && b.Op == "+" {
		// Go string concatenation is Ada's `&`.
		op = "&"
	}
	if op == "" {
		e.fail(fmt.Errorf("emit: unsupported binary op %q", b.Op))
		return ""
	}
	return e.emitBinOperand(b.X) + " " + op + " " + e.emitBinOperand(b.Y)
}

// typedOperand emits x, qualifying a bare integer literal with the Ada
// type of t (when t is an integer type) so a call that is overloaded
// per integer kind — Shl, Shr, Print — resolves.
func (e *emitter) typedOperand(x ir.Expr, t ir.Type) string {
	s := e.emitExpr(x)
	if l, ok := x.(*ir.Lit); ok && l.Kind == ir.LitInt {
		if t == nil {
			t = l.Type // a folded typed constant keeps its kind
		}
		if t == nil {
			t = &ir.IntType{}
		}
		if it, isInt := t.(*ir.IntType); isInt {
			return intsUnit + "." + intsName(it) + "'(" + s + ")"
		}
	}
	return s
}

// shiftCount converts an emitted Go shift count of Go type t to the
// Natural that Shl/Shr take; a literal count is already a valid
// Natural. A byte count (an Ada Character) is its position. An integer
// count is first capped at 64: every count at or past the width shifts
// as 64 does (0, or the sign fill), and a count above Natural'Last
// must not raise where Go yields that result. A negative count still
// raises in the Natural conversion, Go's shift-count panic.
func shiftCount(n string, t ir.Type) string {
	if isDecimalLit(n) {
		return n
	}
	switch t := t.(type) {
	case *ir.ByteType:
		return "Character'Pos (" + n + ")"
	case *ir.IntType:
		if strings.HasPrefix(intsName(t), "Int") {
			// A signed count may be negative: Go's "negative shift
			// amount" panic (Shift_Count raises it with Go's text).
			return intsUnit + ".Shift_Count (" + n + ")"
		}
		return "Natural (" + intsUnit + "." + intsName(t) + "'Min (" + n + ", 64))"
	}
	return "Natural (" + n + ")"
}

// isDecimalLit reports whether s is an unsigned decimal literal as
// emitLit spells one.
func isDecimalLit(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// rtInt converts an emitted Go int to the runtime's Integer (lengths,
// counts, capacities): ADR-0012 decision 6 keeps the runtime APIs on
// Integer/Natural/Positive and converts at the call, where the range
// check is Go's out-of-range panic. A literal needs no conversion.
func rtInt(x string) string {
	if isDecimalLit(x) {
		return x
	}
	return "Integer (" + x + ")"
}

// rtIndex turns an emitted 0-based Go int index into the runtime's
// 1-based Integer index.
func rtIndex(x string) string {
	return rtInt(x) + " + 1"
}

// adaOfBase maps an instantiation base name (the identifier part of
// Slices_Of_<base>) to the Ada type it stands for.
func adaOfBase(base string) string {
	for _, n := range intsNames {
		if base == n {
			return intsUnit + "." + base
		}
	}
	return base
}

// intsNames maps a Go integer kind (ir.IntType.Kind) to its type in
// Gada.Core.Ints (ADR-0012 decision 1). byte/uint8 is ir.ByteType.
var intsNames = map[string]string{
	"": "Int", "int8": "Int8", "int16": "Int16", "int32": "Int32",
	"int64": "Int64", "uint": "Uint", "uint16": "Uint16",
	"uint32": "Uint32", "uint64": "Uint64", "uintptr": "Uintptr",
}

// intsName is t's simple name in Gada.Core.Ints.
func intsName(t *ir.IntType) string {
	if n, ok := intsNames[t.Kind]; ok {
		return n
	}
	return "Int"
}

// unsignedOf names the same-width modular type of a Gada.Core.Ints
// type: the type a value's bits are computed in, and the domain of
// the signed kind's To_<Kind> reading.
var unsignedOf = map[string]string{
	"Int": "Uint", "Int8": "Uint8", "Int16": "Uint16", "Int32": "Uint32",
	"Int64": "Uint64",
}

// emitByteBinOp lowers arithmetic on Go `byte` values, which are Ada
// Characters: the operands go through Character'Pos into the modular
// Gada.Core.Ints.Uint8, whose predefined operators already wrap and
// divide as Go's uint8 does (`bs[i]++` on 255 gives 0), and the result
// goes back through Character'Val. An untyped constant operand is
// already an integer literal. Byte shifts are the numeric-types item's
// (their count operand is not a byte).
func (e *emitter) emitByteBinOp(b *ir.BinOp) string {
	u8 := intsUnit + ".Uint8"
	pos := func(x ir.Expr) string {
		if c, ok := x.(*ir.Convert); ok {
			if _, toByte := c.To.(*ir.ByteType); toByte {
				// A byte constant (translate's byteContext): its
				// value is the Uint8 operand as it stands.
				if l, isLit := c.X.(*ir.Lit); isLit {
					x = l
				}
			}
		}
		if l, ok := x.(*ir.Lit); ok && l.Kind == ir.LitInt {
			return e.emitExpr(l)
		}
		return u8 + " (Character'Pos (" + e.emitExpr(x) + "))"
	}
	var op string
	switch b.Op {
	case "+", "-", "*", "/", "%", "&", "|", "^":
		op = translateBinOp(b.Op)
	case "&^":
		op = "and not"
	default:
		e.fail(fmt.Errorf("emit: byte operator %q is not supported yet (the numeric-types item, roadmap/09-language-completeness.md)", b.Op))
		return ""
	}
	return "Character'Val (" + u8 + "'Pos (" + pos(b.X) + " " + op + " " + pos(b.Y) + "))"
}

// emitBinOperand emits a sub-expression of a BinOp, parenthesising
// it if it is itself a BinOp. This re-imposes the parentheses the
// translator stripped via *ast.ParenExpr; it is conservative but
// always-correct for Phase 1 precedence.
func (e *emitter) emitBinOperand(x ir.Expr) string {
	s := e.emitExpr(x)
	if _, ok := x.(*ir.BinOp); ok || isSignOp(x) {
		return "(" + s + ")"
	}
	return s
}

// isSignOp reports whether x is a unary `-` or `+`. As an operand it
// needs parentheses: Ada rejects `A / -B`, and it reads `-A / B` as
// `-(A / B)`, which differs from Go's `(-A) / B` when A is the
// minimum of its kind (the negation wraps, the quotient does not).
func isSignOp(x ir.Expr) bool {
	u, ok := x.(*ir.UnaryOp)
	return ok && (u.Op == "-" || u.Op == "+")
}

func translateBinOp(goOp string) string {
	switch goOp {
	case "+", "-", "*", "/", "<", ">", "<=", ">=":
		return goOp
	case "==":
		return "="
	case "!=":
		return "/="
	case "&&":
		// Go && and || short-circuit: the right operand is evaluated
		// only when the left one does not decide the result. Ada's
		// plain `and` / `or` evaluate both sides (in either order).
		return "and then"
	case "||":
		return "or else"
	case "%":
		// Go's % truncates toward zero (the result takes the sign of
		// the dividend): that is Ada's `rem`, not `mod`.
		return "rem"
	case "&":
		// Bitwise operators on Go integers: predefined on the modular
		// kinds, overridden to act on the bits for the signed ones
		// (Gada.Core.Ints, ADR-0012 decision 4).
		return "and"
	case "|":
		return "or"
	case "^":
		return "xor"
	}
	return ""
}

func (e *emitter) emitUnaryOp(u *ir.UnaryOp) string {
	s := e.emitExpr(u.X)
	if _, ok := u.X.(*ir.BinOp); ok || isSignOp(u.X) {
		// `- -A` would open an Ada comment, `not -A` does not parse.
		s = "(" + s + ")"
	}
	switch u.Op {
	case "-":
		return "-" + s
	case "+":
		return "+" + s
	case "!":
		return "not " + s
	case "^":
		return "not " + s
	}
	e.fail(fmt.Errorf("emit: unsupported unary op %q", u.Op))
	return s
}

// isJSONUnmarshal reports whether c is `json.Unmarshal(data, &v)` —
// the one stdlib call whose *argument* (not result) is an out-param,
// so it lowers to a procedure call with the target appended after the
// source args: `Gada.Std.Json.Unmarshal (Data, V, Err);`.
func (e *emitter) isJSONUnmarshal(c *ir.Call) bool {
	// Struct-typed calls were rewritten to Json_Unmarshal_T idents by
	// the item-2b pre-pass; the out-arg shape is the same.
	if id, ok := c.Fun.(*ir.Ident); ok {
		return strings.HasPrefix(id.Name, "Json_Unmarshal_")
	}
	sel, ok := c.Fun.(*ir.Selector)
	if !ok || sel.Sel != "Unmarshal" {
		return false
	}
	id, ok := sel.X.(*ir.Ident)
	if !ok {
		return false
	}
	return e.stdlibImports[id.Name] == "Gada.Std.Json"
}

// netMethodCall renders a method call on a Gada.Std.Net-typed local:
// `conn.Read(buf)` -> `Conn.all.Read`, `ip.String()` -> `Ip.To_String`.
// The net import must be present and no local type may shadow the
// name (same misroute guard as the sync dot-call path). ok=false when
// the prefix is not a net-typed local.
func (e *emitter) netMethodCall(s *ir.Selector) (string, bool) {
	id, ok := s.X.(*ir.Ident)
	if !ok {
		return "", false
	}
	if _, netImported := e.stdlibImports["net"]; !netImported {
		return "", false
	}
	nt, ok := e.localTypes[id.Name].(*ir.NamedType)
	if !ok || !netTypeNames[nt.Name] {
		return "", false
	}
	if e.localTypeNames[nt.Name] {
		return "", false
	}
	member := adaIdent(s.Sel)
	if s.Sel == "String" {
		member = "To_String"
	}
	if netAccessTypeNames[nt.Name] {
		return e.emitExpr(s.X) + ".all." + member, true
	}
	return e.emitExpr(s.X) + "." + member, true
}

// emitSelector special-cases `fmt.Println` (the only stdlib symbol
// the Phase 1 corpus uses). Every other selector falls through to a
// dotted Ada reference; that path is exercised in error tests but
// won't produce compilable Ada until later phases plumb proper
// package translation.
func (e *emitter) emitSelector(s *ir.Selector) string {
	// A selector whose prefix is a stdlib import name (`strings.ToUpper`)
	// lowers to the qualified Ada call `Gada.Std.Strings.To_Upper`; the
	// member name goes through goNameToAdaMember (CamelCase → snake).
	if id, ok := s.X.(*ir.Ident); ok {
		if pkg, ok := e.stdlibImports[id.Name]; ok {
			return pkg + "." + goNameToAdaMember(s.Sel)
		}
	}
	// Phase 7: a method call on a Gada.Std.Net value (`conn.Read(b)`,
	// `ip.String()`) lowers to the routed dot-call above.
	if netFun, ok := e.netMethodCall(s); ok {
		return netFun
	}
	// Phase 7: same routing for net/http (`w.Write(b)` -> `W.all.Write`).
	if httpFun, ok := e.httpMethodCall(s); ok {
		return httpFun
	}
	// `fmt.Println` in statement position is intercepted by emitCallStmt
	// (-> emitFmtPrintln), so it never reaches here. Any other selector
	// renders as the Ada dotted form. The selected name goes through
	// adaIdent so a lowercase Go field (`p.count`) lines up with the
	// capitalised record component 5a-i emits (`Count`); it is a no-op
	// on already-exported fields and method names.
	return e.emitExpr(s.X) + "." + adaIdent(s.Sel)
}

// --- identifiers ----------------------------------------------------------

// AdaIdent is the Ada identifier the emitter spells for the Go
// identifier s (see adaIdent). The build driver uses it to reject Go
// names that fold onto one Ada identifier (internal/casefold).
func AdaIdent(s string) string { return adaIdent(s) }

// adaIdent capitalises the first rune of a Go identifier and appends
// `_K` if its lowercase form collides with an Ada reserved word.
// Unlike a trailing underscore (which Ada disallows in identifiers),
// `_K` is always a valid identifier suffix.
//
// Hidden names. Every object, label and subprogram the emitter invents
// (temps, loop cursors, defer closures, …) is spelled `Gada_<Kind>_<N>`
// (or `Gada_<Kind>`): the reserved prefix `Gada_`, then a name that never
// ends in `_K`. A Go identifier whose Ada form would start with the
// reserved prefix — `gada_…` in any letter case, Ada being
// case-insensitive — or that is `gada` itself (the runtime's root
// package) gets the `_K` suffix too. So no Go identifier can map onto a
// hidden name: either its Ada form does not start with `Gada_`, or it
// ends in `_K`, which no hidden name does. Hidden objects that live in
// the emitter's Go-name tables (localTypes, unboundedStrings) are keyed
// by hiddenGo, which contains `·` (not a Go identifier character), so
// they cannot be confused with a user variable there either.
func adaIdent(s string) string {
	if rest, ok := strings.CutPrefix(s, hiddenGoPrefix); ok {
		return hiddenAdaPrefix + rest
	}
	caps := capitalize(s)
	if isAdaReserved(s) || isReservedHiddenName(s) {
		return caps + "_K"
	}
	return caps
}

const (
	// hiddenAdaPrefix starts every emitter-invented Ada name.
	hiddenAdaPrefix = "Gada_"
	// hiddenGoPrefix starts the Go-side key of a hidden object; `·` is
	// not a letter, so no Go identifier has this prefix.
	hiddenGoPrefix = "gada·"
)

// hiddenGo is the Go-side key of the hidden object Gada_<kind>_<n>.
func hiddenGo(kind string, n int) string {
	return fmt.Sprintf("%s%s_%d", hiddenGoPrefix, kind, n)
}

// isReservedHiddenName reports whether the Go identifier s would spell
// a name in the emitter's reserved namespace (see adaIdent).
func isReservedHiddenName(s string) bool {
	l := strings.ToLower(s)
	return l == "gada" || strings.HasPrefix(l, strings.ToLower(hiddenAdaPrefix))
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	if r[0] >= 'a' && r[0] <= 'z' {
		r[0] = r[0] - 'a' + 'A'
	}
	return string(r)
}

// isAdaReserved tests s (lowercased) against the Ada 2022 reserved
// word list. The list is the union of Ada 83/95/2005/2012/2022
// reserved words.
func isAdaReserved(s string) bool {
	switch strings.ToLower(s) {
	case "abort", "abs", "abstract", "accept", "access", "aliased", "all",
		"and", "array", "at", "begin", "body", "case", "constant", "declare",
		"delay", "delta", "digits", "do", "else", "elsif", "end", "entry",
		"exception", "exit", "for", "function", "generic", "goto", "if",
		"in", "interface", "is", "limited", "loop", "mod", "new", "not",
		"null", "of", "or", "others", "out", "overriding", "package",
		"parallel", "pragma", "private", "procedure", "protected", "raise",
		"range", "record", "rem", "renames", "requeue", "return", "reverse",
		"select", "separate", "some", "subtype", "synchronized", "tagged",
		"task", "terminate", "then", "type", "until", "use", "when", "while",
		"with", "xor":
		return true
	}
	return false
}

// typeName maps an IR type to its Ada surface form. Phase 1's four
// basic types are unchanged; Phase 2 adds *ir.SliceType which lowers
// to the corresponding `Slices_Of_<T>.Slice` instantiation alias.
// typeName renders an IR type as its Ada type name. It is a method
// because a NamedType resolves against the file's declarations: a name
// that denotes an interface becomes the class-wide `Name'Class` view
// (RM 3.9.2 — a call on a class-wide operand dispatches), a struct name
// becomes the plain record type, and a name that resolves to neither is
// a loud error.
func (e *emitter) typeName(t ir.Type) (string, error) {
	switch t := t.(type) {
	case *ir.IntType:
		return intsUnit + "." + intsName(t), nil
	case *ir.StringType:
		return "String", nil
	case *ir.BoolType:
		return "Boolean", nil
	case *ir.Float64Type:
		return "Long_Float", nil
	case *ir.ByteType:
		return "Character", nil
	case *ir.ErrorType:
		return "Gada.Std.Errors.Error_Access", nil
	case *ir.AnyType:
		return anyPkg + ".Any_Value", nil
	case *ir.NamedType:
		if e.interfaceNames[t.Name] {
			return adaIdent(t.Name) + "'Class", nil
		}
		if _, ok := e.structByName[t.Name]; ok {
			return adaIdent(t.Name), nil
		}
		if pkg, ok := e.stdlibValueType(t.Name); ok {
			return pkg, nil
		}
		return "", fmt.Errorf("emit: type %q is not a struct or interface; only struct and interface types are usable as value types yet (a named scalar or an undefined/cross-package type reaches here)", t.Name)
	case *ir.SliceType:
		switch t.Elem.(type) {
		case *ir.StringType:
			return "Gada.Std.Strings.String_Slice", nil
		case *ir.ByteType:
			return "Gada.Std.Bytes.Byte_Slice", nil
		}
		pkg, err := slicePkgFor(t.Elem)
		if err != nil {
			return "", err
		}
		return pkg + ".Slice", nil
	case *ir.MapType:
		pkg, err := mapPkgFor(t)
		if err != nil {
			return "", err
		}
		return pkg + ".Map", nil
	case *ir.ChanType:
		pkg, err := e.chanPkgForT(t.Elem)
		if err != nil {
			return "", err
		}
		return pkg + ".Channel", nil
	case *ir.PointerType:
		// v1: stdlib pointer types (*http.Request) map to the port's
		// access type (`Gada.Std.Http.Request_Access`).
		if nt, ok := t.Elem.(*ir.NamedType); ok {
			if pkg, ok := e.stdlibValueType(nt.Name); ok {
				return pkg + "_Access", nil
			}
		}
		return "", fmt.Errorf("emit: pointer type over %T not supported (v1: stdlib types only)", t.Elem)
	case nil:
		return "", fmt.Errorf("emit: missing type")
	}
	return "", fmt.Errorf("emit: unsupported type %T", t)
}
