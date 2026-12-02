package translate

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"

	"github.com/gada-lang/gada/compiler/internal/ir"
)

// parseSrc parses a one-file package and translates it with the given
// types.Info (nil for the parser-only corpus path).
func parseSrc(t *testing.T, src string, info *types.Info) *ir.Package {
	t.Helper()
	fset := token.NewFileSet()
	af, err := parser.ParseFile(fset, "x.go", src, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	pkg, err := File(af, info)
	if err != nil {
		t.Fatalf("translate: %v", err)
	}
	return pkg
}

// TestStdlibCallExpression pins the Phase 5 wave-1 lowering: a
// stdlib-qualified call in expression position becomes an *ir.Call
// with a Selector Fun and fallback ResultTypes (parser-only path).
func TestStdlibCallExpression(t *testing.T) {
	t.Parallel()
	pkg := parseSrc(t, `package p

import (
	"os"
	"strings"
)

func f(path string) {
	data, err := os.ReadFile(path)
	words := strings.Fields(string(data))
	_ = words
	_ = err
}
`, nil)
	fn := pkg.Files[0].Decls[0].(*ir.Function)
	// Head decls: the 2-LHS out-call and the 1-LHS call.
	a0 := fn.Body[0].(*ir.Assign)
	if len(a0.LHS) != 2 || len(a0.RHS) != 1 {
		t.Fatalf("decl0 shape = %d/%d", len(a0.LHS), len(a0.RHS))
	}
	c0, ok := a0.RHS[0].(*ir.Call)
	if !ok {
		t.Fatalf("decl0 RHS = %T, want *ir.Call", a0.RHS[0])
	}
	sel, ok := c0.Fun.(*ir.Selector)
	if !ok || sel.Sel != "ReadFile" {
		t.Fatalf("call fun = %#v", c0.Fun)
	}
	if len(c0.ResultTypes) != 2 ||
		c0.ResultTypes[0].NodeKind() != "SliceType" ||
		c0.ResultTypes[1].NodeKind() != "ErrorType" {
		t.Fatalf("ReadFile ResultTypes = %#v", c0.ResultTypes)
	}
	a1 := fn.Body[1].(*ir.Assign)
	c1 := a1.RHS[0].(*ir.Call)
	if sel, ok := c1.Fun.(*ir.Selector); !ok || sel.Sel != "Fields" {
		t.Fatalf("decl1 fun = %#v", c1.Fun)
	}
	if len(c1.ResultTypes) != 1 || c1.ResultTypes[0].NodeKind() != "SliceType" {
		t.Fatalf("Fields ResultTypes = %#v", c1.ResultTypes)
	}
	// string(data) is a builtin conversion, not a Call.
	if _, ok := c1.Args[0].(*ir.BuiltinCall); !ok {
		t.Fatalf("Fields arg = %T, want *ir.BuiltinCall (string conversion)", c1.Args[0])
	}
}

// TestStdlibCallRejectsNonStdlib pins that selector calls on
// non-stdlib prefixes still fall through to the loud error.
func TestStdlibCallRejectsNonStdlib(t *testing.T) {
	t.Parallel()
	_, err := func() (*ir.Package, error) {
		fset := token.NewFileSet()
		af, perr := parser.ParseFile(fset, "x.go", `package p

func f(x int) int {
	return x
}

func g() {
	f(f(1))
}
`, parser.AllErrors)
		if perr != nil {
			t.Fatalf("parse: %v", perr)
		}
		return File(af, nil)
	}()
	if err == nil {
		t.Fatal("expected general call-as-expression error")
	}
}

// TestNilIdent pins the nil literal lowering.
func TestNilIdent(t *testing.T) {
	t.Parallel()
	got := transIdent(&ast.Ident{Name: "nil"})
	lit, ok := got.(*ir.Lit)
	if !ok || lit.Kind != ir.LitNil {
		t.Fatalf("transIdent(nil) = %#v, want Lit nil", got)
	}
}

// TestGoTypesToIR covers the go/types → IR conversion used for call
// result types, including tuples, slices, and the named error type.
func TestGoTypesToIR(t *testing.T) {
	t.Parallel()
	errType := types.Universe.Lookup("error").Type()
	cases := []struct {
		name string
		t    types.Type
		want string // NodeKind of first result
	}{
		{"int", types.Typ[types.Int], "IntType"},
		{"string", types.Typ[types.String], "StringType"},
		{"bool", types.Typ[types.Bool], "BoolType"},
		{"float64", types.Typ[types.Float64], "Float64Type"},
		{"byte", types.Typ[types.Byte], "ByteType"},
		{"[]string", types.NewSlice(types.Typ[types.String]), "SliceType"},
		{"[]byte", types.NewSlice(types.Typ[types.Byte]), "SliceType"},
		{"error", errType, "ErrorType"},
		{"chan int", types.NewChan(types.SendRecv, types.Typ[types.Int]), "ChanType"},
		{"named Time", types.NewNamed(types.NewTypeName(0, nil, "Time", nil), nil, nil), "NamedType"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rts := (&translator{}).goTypesToIR(tc.t)
			if len(rts) != 1 || rts[0] == nil || rts[0].NodeKind() != tc.want {
				t.Fatalf("(&translator{}).goTypesToIR(%s) = %#v, want 1 result of kind %s", tc.name, rts, tc.want)
			}
		})
	}
	// Tuple expands to one IR type per result.
	tup := types.NewTuple(
		types.NewVar(0, nil, "d", types.NewSlice(types.Typ[types.Byte])),
		types.NewVar(0, nil, "e", errType),
	)
	rts := (&translator{}).goTypesToIR(tup)
	if len(rts) != 2 || rts[0].NodeKind() != "SliceType" || rts[1].NodeKind() != "ErrorType" {
		t.Fatalf("(&translator{}).goTypesToIR(tuple) = %#v", rts)
	}
	// Phase 7: pointer shapes are carried as PointerType (emit later
	// rejects non-stdlib pointees loudly).
	rts = (&translator{}).goTypesToIR(types.NewPointer(types.Typ[types.Int]))
	if len(rts) != 1 || rts[0].NodeKind() != "PointerType" {
		t.Fatalf("(&translator{}).goTypesToIR(*int) = %#v, want [PointerType]", rts)
	}
	// Unknown shapes yield nil entries (callers fail loudly).
	if rts := (&translator{}).goTypesToIR(types.NewSignatureType(nil, nil, nil, nil, nil, false)); len(rts) != 1 || rts[0] != nil {
		t.Fatalf("(&translator{}).goTypesToIR(func) = %#v, want [nil]", rts)
	}
	if rts := (&translator{}).goTypesToIR(nil); rts != nil {
		t.Fatalf("(&translator{}).goTypesToIR(nil) = %#v, want nil", rts)
	}
}

// TestResetFileContextAliasedImport pins alias handling: an aliased
// import binds the alias name, not the path's last segment.
func TestResetFileContextAliasedImport(t *testing.T) {
	t.Parallel()
	fset := token.NewFileSet()
	af, err := parser.ParseFile(fset, "x.go", `package p

import s "strings"

func f() { s.TrimSpace("x") }
`, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	tr, err := newTranslator(af, nil)
	if err != nil {
		t.Fatalf("newTranslator: %v", err)
	}
	if tr.imports["s"] != "strings" {
		t.Fatalf("imports = %v, want s→strings", tr.imports)
	}
	if _, ok := tr.imports["strings"]; ok {
		t.Fatalf("imports should not bind the path segment for an alias: %v", tr.imports)
	}
}

// TestFileRecordsImportAliases is the regression test for PR #45 review
// #13: a renamed import must reach the IR so the emitter resolves
// `str.ToUpper` through the same local name the translator bound.
func TestFileRecordsImportAliases(t *testing.T) {
	t.Parallel()
	pkg := parseSrc(t, `package p

import (
	"os"
	str "strings"
)

func f(s string) string { return str.ToUpper(s) }
`, nil)
	f := pkg.Files[0]
	if got := f.Aliases["strings"]; got != "str" {
		t.Fatalf("Aliases[strings] = %q, want str (aliases %v)", got, f.Aliases)
	}
	if _, ok := f.Aliases["os"]; ok {
		t.Fatalf("unaliased import must not be recorded: %v", f.Aliases)
	}
}

// TestStdlibCallRejections pins the ok=false shapes: non-selector Fun,
// non-Ident prefix, unknown prefix, and a non-stdlib import path.
func TestStdlibCallRejections(t *testing.T) {
	t.Parallel()
	tr, err := newTranslator(&ast.File{Name: &ast.Ident{Name: "p"}, Imports: []*ast.ImportSpec{
		{Path: &ast.BasicLit{Kind: token.STRING, Value: `"strings"`}},
		{Path: &ast.BasicLit{Kind: token.STRING, Value: `"example.com/x"`}},
	}}, nil)
	if err != nil {
		t.Fatalf("newTranslator: %v", err)
	}
	mk := func(fun ast.Expr) *ast.CallExpr {
		return &ast.CallExpr{Fun: fun, Args: []ast.Expr{&ast.Ident{Name: "s"}}}
	}
	if _, ok, err := tr.stdlibCall(mk(&ast.Ident{Name: "len"})); ok || err != nil {
		t.Errorf("bare ident fun: ok=%v err=%v", ok, err)
	}
	if _, ok, err := tr.stdlibCall(mk(&ast.SelectorExpr{
		X: &ast.ParenExpr{X: &ast.Ident{Name: "strings"}}, Sel: &ast.Ident{Name: "TrimSpace"},
	})); ok || err != nil {
		t.Errorf("non-ident prefix: ok=%v err=%v", ok, err)
	}
	if _, ok, err := tr.stdlibCall(mk(&ast.SelectorExpr{
		X: &ast.Ident{Name: "unknown"}, Sel: &ast.Ident{Name: "F"},
	})); ok || err != nil {
		t.Errorf("unknown prefix: ok=%v err=%v", ok, err)
	}
	if _, ok, err := tr.stdlibCall(mk(&ast.SelectorExpr{
		X: &ast.Ident{Name: "x"}, Sel: &ast.Ident{Name: "F"},
	})); ok || err != nil {
		t.Errorf("non-stdlib import: ok=%v err=%v", ok, err)
	}
	if _, ok, err := tr.stdlibCall(mk(&ast.SelectorExpr{
		X: &ast.Ident{Name: "strings"}, Sel: &ast.Ident{Name: "TrimSpace"},
	})); !ok || err != nil {
		t.Errorf("strings.TrimSpace: ok=%v err=%v", ok, err)
	}
	if _, err := newTranslator(&ast.File{Name: &ast.Ident{Name: "p"}, Imports: []*ast.ImportSpec{
		{Path: &ast.BasicLit{Kind: token.STRING, Value: `"bad`}},
	}}, nil); err == nil {
		t.Errorf("expected bad-import-path error")
	}
}

// TestNetMethodCallResultTypes pins the Phase 7 translate change:
// a method call (`conn.Read(buf)`) on a net.Conn-typed local gets its
// result types from *types.Info (so emit can lower `n, err :=
// conn.Read(buf)` as a 2-LHS out-call), and `make ([]byte, 64)`
// translates to *ir.MakeSlice.
func TestNetMethodCallResultTypes(t *testing.T) {
	t.Parallel()
	src := `package p

import "net"

func f() {
	var conn net.Conn
	buf := make([]byte, 64)
	n, err := conn.Read(buf)
	_, _ = n, err
	_ = conn
}
`
	fset := token.NewFileSet()
	af, err := parser.ParseFile(fset, "x.go", src, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	conf := types.Config{Importer: importer.Default()}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs:  map[*ast.Ident]types.Object{},
		Uses:  map[*ast.Ident]types.Object{},
	}
	if _, err = conf.Check("p", fset, []*ast.File{af}, info); err != nil {
		t.Fatalf("typecheck: %v", err)
	}
	tr, err := newTranslator(af, info)
	if err != nil {
		t.Fatalf("newTranslator: %v", err)
	}
	fn := af.Decls[1].(*ast.FuncDecl)
	// buf := make([]byte, 64)
	bufAssign := fn.Body.List[1].(*ast.AssignStmt)
	ms, msErr := transExpr(bufAssign.Rhs[0])
	if msErr != nil {
		t.Fatalf("make([]byte, 64) did not translate: %v", msErr)
	}
	mk, isMS := ms.(*ir.MakeSlice)
	if !isMS || mk.Elem.NodeKind() != "ByteType" || mk.Len == nil {
		t.Fatalf("MakeSlice = %#v", ms)
	}
	// n, err := conn.Read(buf)
	readAssign := fn.Body.List[2].(*ast.AssignStmt)
	call, err := tr.transExpr(readAssign.Rhs[0])
	if err != nil {
		t.Fatalf("transExpr(conn.Read): %v", err)
	}
	c, isCall := call.(*ir.Call)
	if !isCall {
		t.Fatalf("conn.Read translated to %T, want *ir.Call", call)
	}
	if len(c.ResultTypes) != 2 ||
		c.ResultTypes[0].NodeKind() != "IntType" ||
		c.ResultTypes[1].NodeKind() != "ErrorType" {
		t.Fatalf("method-call ResultTypes = %#v", c.ResultTypes)
	}
}

// TestTranslatorMiscArms covers the remaining stdlib.go branches: the
// transExpr test wrapper, stdlibCall arg-error propagation, the
// info-backed ResultTypes path, and a bare (unnamed) error interface.
func TestTranslatorMiscArms(t *testing.T) {
	t.Parallel()
	// transExpr wrapper works standalone.
	if _, err := transExpr(&ast.Ident{Name: "x"}); err != nil {
		t.Fatalf("transExpr wrapper: %v", err)
	}
	// stdlibCall propagates arg translation errors (func lit is unsupported).
	tr := &translator{imports: map[string]string{"strings": "strings"}}
	bad := &ast.CallExpr{
		Fun: &ast.SelectorExpr{X: &ast.Ident{Name: "strings"}, Sel: &ast.Ident{Name: "Fields"}},
		Args: []ast.Expr{&ast.FuncLit{
			Type: &ast.FuncType{},
			Body: &ast.BlockStmt{},
		}},
	}
	if _, _, err := tr.stdlibCall(bad); err == nil {
		t.Fatal("expected arg-translation error to propagate")
	}
	// info-backed ResultTypes: type-check a tiny source with go/types.
	src := `package p

import "strings"

func f(s string) []string { return strings.Fields(s) }
`
	fset := token.NewFileSet()
	af, err := parser.ParseFile(fset, "x.go", src, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	conf := types.Config{Importer: importer.Default()}
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}}
	_, err = conf.Check("p", fset, []*ast.File{af}, info)
	if err != nil {
		t.Fatalf("typecheck: %v", err)
	}
	tr2, err := newTranslator(af, info)
	if err != nil {
		t.Fatalf("newTranslator: %v", err)
	}
	call := af.Decls[1].(*ast.FuncDecl).Body.List[0].(*ast.ReturnStmt).Results[0].(*ast.CallExpr)
	c, ok, err := tr2.stdlibCall(call)
	if !ok || err != nil {
		t.Fatalf("stdlibCall: ok=%v err=%v", ok, err)
	}
	if len(c.ResultTypes) != 1 || c.ResultTypes[0].NodeKind() != "SliceType" {
		t.Fatalf("info-backed ResultTypes = %#v", c.ResultTypes)
	}
	// Bare (unnamed) one-method Error interface also maps to ErrorType.
	iface := types.NewInterfaceType([]*types.Func{
		types.NewFunc(0, nil, "Error", types.NewSignatureType(nil, nil, nil,
			types.NewTuple(), types.NewTuple(types.NewVar(0, nil, "", types.Typ[types.String])), false)),
	}, nil)
	if got := (&translator{}).goOneToIR(iface); got == nil || got.NodeKind() != "ErrorType" {
		t.Fatalf("goOneToIR(bare error iface) = %#v", got)
	}
}

// TestDeclStmtVarErrors pins the rejection paths of Phase 6's `var x T`
// DeclStmt handling: only single-name, no-initializer var specs of a
// single spec group are accepted.
func TestDeclStmtVarErrors(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		src  string
	}{
		{"const", "package p\nfunc f() { const c = 1 }\n"},
		{"multi-spec", "package p\nfunc f() { var (a int; b int) }\n"},
		{"multi-name", "package p\nfunc f() { var a, b int }\n"},
		{"multi-name-init", "package p\nfunc f() { var a, b = 1, 2 }\n"},
		{"bad-type", "package p\nfunc f() { var a [2]int }\n"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fset := token.NewFileSet()
			af, err := parser.ParseFile(fset, "x.go", tc.src, parser.AllErrors)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if _, err := File(af, nil); err == nil {
				t.Fatalf("File(%s) succeeded, want error", tc.name)
			}
		})
	}
}

// TestTransTypeSelectorExpr pins qualified type expressions:
// `sync.Mutex` becomes NamedType{"Mutex"}; a non-ident qualifier is
// rejected.
func TestTransTypeSelectorExpr(t *testing.T) {
	t.Parallel()
	tr := &translator{}
	got, err := tr.transType(&ast.SelectorExpr{
		X:   &ast.Ident{Name: "sync"},
		Sel: &ast.Ident{Name: "Mutex"},
	})
	if err != nil {
		t.Fatalf("transType(sync.Mutex): %v", err)
	}
	if nt, ok := got.(*ir.NamedType); !ok || nt.Name != "Mutex" {
		t.Fatalf("transType(sync.Mutex) = %#v, want NamedType{Mutex}", got)
	}
	if _, err := tr.transType(&ast.SelectorExpr{
		X:   &ast.SelectorExpr{X: &ast.Ident{Name: "a"}, Sel: &ast.Ident{Name: "b"}},
		Sel: &ast.Ident{Name: "C"},
	}); err == nil {
		t.Fatal("transType(a.b.C) succeeded, want error")
	}
}

// TestDeclStmtVarWithInit pins that `var a = 1` lowers to a normal
// defining assign (legal Go, equivalent to `a := 1`).
func TestDeclStmtVarWithInit(t *testing.T) {
	t.Parallel()
	pkg := parseSrc(t, "package p\nfunc f() { var a = 1 }\n", nil)
	fn := pkg.Files[0].Decls[0].(*ir.Function)
	a, ok := fn.Body[0].(*ir.Assign)
	if !ok || !a.Define {
		t.Fatalf("body[0] = %T, want defining Assign", fn.Body[0])
	}
	if _, ok := a.RHS[0].(*ir.Lit); !ok {
		t.Fatalf("RHS = %T, want *ir.Lit", a.RHS[0])
	}
}

// TestByteSliceConversion pins the Phase 7 `[]byte(s)` conversion:
// a CallExpr whose Fun is *ast.ArrayType (byte elem, no length)
// translates to BuiltinCall{Name: "bytes"} so the emitter can lower
// it to Gada.Std.Bytes.To_Bytes.
func TestByteSliceConversion(t *testing.T) {
	t.Parallel()
	src := `package p

func f(s string) {
	b := []byte(s)
	_ = b
}
`
	fset := token.NewFileSet()
	af, err := parser.ParseFile(fset, "x.go", src, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	conf := types.Config{Importer: importer.Default()}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs:  map[*ast.Ident]types.Object{},
		Uses:  map[*ast.Ident]types.Object{},
	}
	if _, err = conf.Check("p", fset, []*ast.File{af}, info); err != nil {
		t.Fatalf("typecheck: %v", err)
	}
	tr, err := newTranslator(af, info)
	if err != nil {
		t.Fatalf("newTranslator: %v", err)
	}
	fn := af.Decls[0].(*ast.FuncDecl)
	assign := fn.Body.List[0].(*ast.AssignStmt)
	e, err := tr.transExpr(assign.Rhs[0])
	if err != nil {
		t.Fatalf("transExpr([]byte(s)): %v", err)
	}
	bc, ok := e.(*ir.BuiltinCall)
	if !ok || bc.Name != "bytes" || len(bc.Args) != 1 {
		t.Fatalf("[]byte(s) translated to %#v, want BuiltinCall bytes", e)
	}
}

// TestJsonCalls pins the Phase 7 encoding/json translation:
// `json.Marshal(x)` resolves its ( []byte, error ) result types from
// *types.Info, and `json.Unmarshal(data, &v)` drops the `&` so the
// emitter can pass v as an out-arg.
func TestJsonCalls(t *testing.T) {
	t.Parallel()
	src := `package p

import (
	"encoding/json"
)

func f(data []byte, v int) {
	b, err := json.Marshal(v)
	_, _ = b, err
	err2 := json.Unmarshal(data, &v)
	_ = err2
}
`
	fset := token.NewFileSet()
	af, err := parser.ParseFile(fset, "x.go", src, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	conf := types.Config{Importer: importer.Default()}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs:  map[*ast.Ident]types.Object{},
		Uses:  map[*ast.Ident]types.Object{},
	}
	if _, err = conf.Check("p", fset, []*ast.File{af}, info); err != nil {
		t.Fatalf("typecheck: %v", err)
	}
	tr, err := newTranslator(af, info)
	if err != nil {
		t.Fatalf("newTranslator: %v", err)
	}
	fn := af.Decls[1].(*ast.FuncDecl)
	// b, err := json.Marshal(v)
	mAssign := fn.Body.List[0].(*ast.AssignStmt)
	mc, err := tr.transExpr(mAssign.Rhs[0])
	if err != nil {
		t.Fatalf("transExpr(json.Marshal): %v", err)
	}
	mcall, ok := mc.(*ir.Call)
	if !ok {
		t.Fatalf("json.Marshal translated to %T, want *ir.Call", mc)
	}
	if len(mcall.ResultTypes) != 2 ||
		mcall.ResultTypes[0].NodeKind() != "SliceType" ||
		mcall.ResultTypes[1].NodeKind() != "ErrorType" {
		t.Fatalf("Marshal ResultTypes = %#v", mcall.ResultTypes)
	}
	// err2 := json.Unmarshal(data, &v)
	uAssign := fn.Body.List[2].(*ast.AssignStmt)
	uc, err := tr.transExpr(uAssign.Rhs[0])
	if err != nil {
		t.Fatalf("transExpr(json.Unmarshal): %v", err)
	}
	ucall, ok := uc.(*ir.Call)
	if !ok {
		t.Fatalf("json.Unmarshal translated to %T, want *ir.Call", uc)
	}
	if len(ucall.ResultTypes) != 1 ||
		ucall.ResultTypes[0].NodeKind() != "ErrorType" {
		t.Fatalf("Unmarshal ResultTypes = %#v", ucall.ResultTypes)
	}
	if len(ucall.Args) != 2 {
		t.Fatalf("Unmarshal args = %d, want 2", len(ucall.Args))
	}
	id, ok := ucall.Args[1].(*ir.Ident)
	if !ok || id.Name != "v" {
		t.Fatalf("Unmarshal arg[1] = %#v, want Ident v (& stripped)",
			ucall.Args[1])
	}
}

// TestHTTPNetTranslate pins the Phase 7 net/http translate changes:
// `*http.Request` translates to *ir.PointerType (Elem = NamedType
// Request), `http.ListenAndServe(addr, nil)` drops the nil handler
// argument, and `http.HandleFunc("/echo", g)` passes both arguments
// through untouched.
func TestHTTPNetTranslate(t *testing.T) {
	t.Parallel()
	src := `package p

import "net/http"

func f() {
	var r *http.Request
	_ = r
	_ = http.ListenAndServe("127.0.0.1:8080", nil)
	http.HandleFunc("/echo", g)
}

func g(w http.ResponseWriter, r *http.Request) {}
`
	fset := token.NewFileSet()
	af, err := parser.ParseFile(fset, "x.go", src, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	conf := types.Config{Importer: importer.Default()}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs:  map[*ast.Ident]types.Object{},
		Uses:  map[*ast.Ident]types.Object{},
	}
	if _, err = conf.Check("p", fset, []*ast.File{af}, info); err != nil {
		t.Fatalf("typecheck: %v", err)
	}
	tr, err := newTranslator(af, info)
	if err != nil {
		t.Fatalf("newTranslator: %v", err)
	}
	fn := af.Decls[1].(*ast.FuncDecl)
	// var r *http.Request
	gd := fn.Body.List[0].(*ast.DeclStmt).Decl.(*ast.GenDecl)
	vs := gd.Specs[0].(*ast.ValueSpec)
	typ, err := tr.transType(vs.Type)
	if err != nil {
		t.Fatalf("transType(*http.Request): %v", err)
	}
	pt, ok := typ.(*ir.PointerType)
	if !ok {
		t.Fatalf("*http.Request translated to %T, want *ir.PointerType", typ)
	}
	if nt, ok := pt.Elem.(*ir.NamedType); !ok || nt.Name != "Request" {
		t.Fatalf("PointerType.Elem = %#v, want NamedType Request", pt.Elem)
	}
	// _ = http.ListenAndServe("127.0.0.1:8080", nil)
	lasStmt := fn.Body.List[2].(*ast.AssignStmt)
	lasCall := lasStmt.Rhs[0].(*ast.CallExpr)
	las, ok, err := tr.stdlibCall(lasCall)
	if err != nil || !ok {
		t.Fatalf("stdlibCall(ListenAndServe) = %v, %v, %v", las, ok, err)
	}
	if len(las.Args) != 1 {
		t.Fatalf("ListenAndServe args = %d, want 1 (nil stripped)", len(las.Args))
	}
	if len(las.ResultTypes) != 1 ||
		las.ResultTypes[0].NodeKind() != "ErrorType" {
		t.Fatalf("ListenAndServe ResultTypes = %#v", las.ResultTypes)
	}
	// http.HandleFunc("/echo", g)
	hfStmt := fn.Body.List[3].(*ast.ExprStmt)
	hfCall := hfStmt.X.(*ast.CallExpr)
	hf, ok, err := tr.stdlibCall(hfCall)
	if err != nil || !ok {
		t.Fatalf("stdlibCall(HandleFunc) = %v, %v, %v", hf, ok, err)
	}
	if len(hf.Args) != 2 {
		t.Fatalf("HandleFunc args = %d, want 2", len(hf.Args))
	}
	sel, ok := hf.Fun.(*ir.Selector)
	if !ok || sel.Sel != "HandleFunc" {
		t.Fatalf("HandleFunc Fun = %#v", hf.Fun)
	}
}

// TestHTTPClientTranslate pins the Phase 7 net/http client result
// types: `http.Get(url)` (stdlibCall path) and `c.Post(...)` (method
// call path) both resolve to (*http.Response, error) — PointerType
// over NamedType Response, then ErrorType — via go/types.
func TestHTTPClientTranslate(t *testing.T) {
	t.Parallel()
	src := `package p

import "net/http"

func f() {
	var c http.Client
	resp, err := http.Get("http://x/")
	_, _ = resp, err
	r2, e2 := c.Post("http://x/", "text/plain", nil)
	_, _ = r2, e2
	_ = c
}
`
	fset := token.NewFileSet()
	af, err := parser.ParseFile(fset, "x.go", src, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	conf := types.Config{Importer: importer.Default()}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs:  map[*ast.Ident]types.Object{},
		Uses:  map[*ast.Ident]types.Object{},
	}
	if _, err = conf.Check("p", fset, []*ast.File{af}, info); err != nil {
		t.Fatalf("typecheck: %v", err)
	}
	tr, err := newTranslator(af, info)
	if err != nil {
		t.Fatalf("newTranslator: %v", err)
	}
	fn := af.Decls[1].(*ast.FuncDecl)
	check := func(stmt ast.Stmt, want string) {
		t.Helper()
		as := stmt.(*ast.AssignStmt)
		got, err := tr.transExpr(as.Rhs[0])
		if err != nil {
			t.Fatalf("transExpr: %v", err)
		}
		c, ok := got.(*ir.Call)
		if !ok {
			t.Fatalf("translated to %T, want *ir.Call", got)
		}
		if len(c.ResultTypes) != 2 ||
			c.ResultTypes[0].NodeKind() != "PointerType" ||
			c.ResultTypes[1].NodeKind() != "ErrorType" {
			t.Fatalf("%s ResultTypes = %#v, want [PointerType, ErrorType]",
				want, c.ResultTypes)
		}
		pt := c.ResultTypes[0].(*ir.PointerType)
		if nt, ok := pt.Elem.(*ir.NamedType); !ok || nt.Name != "Response" {
			t.Fatalf("%s pointee = %#v, want NamedType Response", want, pt.Elem)
		}
	}
	check(fn.Body.List[1], "http.Get")
	check(fn.Body.List[3], "c.Post")
}

// TestHTTPPostNewReaderUnwrap pins the Phase 7 translate rule:
// `http.Post(url, ct, bytes.NewReader(b))` unwraps the NewReader so
// the emitter passes the Byte_Slice directly — the port's Post takes
// the body as a Byte_Slice, not an io.Reader.
func TestHTTPPostNewReaderUnwrap(t *testing.T) {
	t.Parallel()
	src := `package p

import (
	"bytes"
	"net/http"
)

func f() {
	_, _ = http.Post("http://x/", "application/json", bytes.NewReader([]byte("{}")))
}
`
	fset := token.NewFileSet()
	af, err := parser.ParseFile(fset, "x.go", src, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	conf := types.Config{Importer: importer.Default()}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs:  map[*ast.Ident]types.Object{},
		Uses:  map[*ast.Ident]types.Object{},
	}
	if _, err = conf.Check("p", fset, []*ast.File{af}, info); err != nil {
		t.Fatalf("typecheck: %v", err)
	}
	tr, err := newTranslator(af, info)
	if err != nil {
		t.Fatalf("newTranslator: %v", err)
	}
	fn := af.Decls[1].(*ast.FuncDecl)
	assign := fn.Body.List[0].(*ast.AssignStmt)
	postCall := assign.Rhs[0].(*ast.CallExpr)
	post, ok, err := tr.stdlibCall(postCall)
	if err != nil || !ok {
		t.Fatalf("stdlibCall(Post) = %v, %v, %v", post, ok, err)
	}
	if len(post.Args) != 3 {
		t.Fatalf("Post args = %d, want 3", len(post.Args))
	}
	if _, stillCall := post.Args[2].(*ir.Call); stillCall {
		t.Fatalf("Post body arg still a call (NewReader not unwrapped): %#v", post.Args[2])
	}
}

// parseSrcInfo parses and type-checks a one-file package, then
// translates it with the real *types.Info (the driver path), so call
// result types come from go/types rather than the fallback table.
func parseSrcInfo(t *testing.T, src string) *ir.Package {
	t.Helper()
	fset := token.NewFileSet()
	af, err := parser.ParseFile(fset, "x.go", src, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	conf := types.Config{Importer: importer.Default()}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs:  map[*ast.Ident]types.Object{},
		Uses:  map[*ast.Ident]types.Object{},
	}
	if _, err = conf.Check("p", fset, []*ast.File{af}, info); err != nil {
		t.Fatalf("typecheck: %v", err)
	}
	pkg, err := File(af, info)
	if err != nil {
		t.Fatalf("translate: %v", err)
	}
	return pkg
}

// TestHmacNewRewrite pins the wave-4 hmac.New(sha256.New, key) rewrite:
// the hash-constructor func value becomes the enum-tag selector
// `hmac.Sha256`, and the result type is pinned to the port's concrete
// Hmac type (Go's hash.Hash interface has no v1 Ada counterpart).
func TestHmacNewRewrite(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		pkg  string // hash package import path
		name string // expected enum tag
	}{
		{"crypto/sha256", "Sha256"},
		{"crypto/sha512", "Sha512"},
		{"crypto/sha1", "Sha1"},
		{"crypto/md5", "Md5"},
	} {
		src := `package p

import (
	"crypto/hmac"
	"` + tc.pkg + `"
)

func f(key []byte) {
	mac := hmac.New(` + tc.pkg[strings.LastIndex(tc.pkg, "/")+1:] + `.New, key)
	mac.Write(key)
	_ = mac
}
`
		pkg := parseSrcInfo(t, src)
		fn := pkg.Files[0].Decls[0].(*ir.Function)
		a0 := fn.Body[0].(*ir.Assign)
		c, ok := a0.RHS[0].(*ir.Call)
		if !ok {
			t.Fatalf("%s: decl0 RHS = %T, want *ir.Call", tc.name, a0.RHS[0])
		}
		sel, ok := c.Fun.(*ir.Selector)
		if !ok || sel.Sel != "New" {
			t.Fatalf("%s: call fun = %#v, want hmac.New", tc.name, c.Fun)
		}
		if len(c.Args) != 2 {
			t.Fatalf("%s: hmac.New args = %d, want 2", tc.name, len(c.Args))
		}
		asel, ok := c.Args[0].(*ir.Selector)
		if !ok || asel.Sel != tc.name {
			t.Fatalf("%s: args[0] = %#v, want selector hmac.%s", tc.name, c.Args[0], tc.name)
		}
		if xid, ok := asel.X.(*ir.Ident); !ok || xid.Name != "hmac" {
			t.Fatalf("%s: args[0] prefix = %#v, want ident hmac", tc.name, asel.X)
		}
		if len(c.ResultTypes) != 1 || c.ResultTypes[0].NodeKind() != "NamedType" {
			t.Fatalf("%s: ResultTypes = %#v, want [NamedType Hmac]", tc.name, c.ResultTypes)
		}
		if nt := c.ResultTypes[0].(*ir.NamedType); nt.Name != "Hmac" {
			t.Fatalf("%s: result type name = %q, want Hmac", tc.name, nt.Name)
		}
	}
}

// TestByteArrayResultType pins that a [N]byte call result (sha256.Sum256)
// maps to the []byte slice IR type, since the wave-4 hash ports return
// Byte_Slice vectors.
func TestByteArrayResultType(t *testing.T) {
	t.Parallel()
	pkg := parseSrcInfo(t, `package p

import (
	"crypto/sha256"
	"encoding/hex"
)

func f(msg []byte) {
	sum := sha256.Sum256(msg)
	s := hex.EncodeToString(sum[:])
	_ = s
}
`)
	fn := pkg.Files[0].Decls[0].(*ir.Function)
	a0 := fn.Body[0].(*ir.Assign)
	c, ok := a0.RHS[0].(*ir.Call)
	if !ok {
		t.Fatalf("decl0 RHS = %T, want *ir.Call", a0.RHS[0])
	}
	if len(c.ResultTypes) != 1 || c.ResultTypes[0].NodeKind() != "SliceType" {
		t.Fatalf("Sum256 ResultTypes = %#v, want [SliceType]", c.ResultTypes)
	}
	if st, ok := c.ResultTypes[0].(*ir.SliceType); !ok ||
		st.Elem.NodeKind() != "ByteType" {
		t.Fatalf("Sum256 result elem = %#v, want ByteType", c.ResultTypes[0])
	}
}

// TestStdlibParamTypes: a stdlib call records the Go type of the
// parameter each argument binds to, so the emitter can convert a Go
// int to the port's Ada Integer (ADR-0012 decision 6). A variadic tail
// repeats its element type; a callee without a signature yields nil.
func TestStdlibParamTypes(t *testing.T) {
	t.Parallel()
	src := `package p

import "strings"

func f(s string, n int) {
	_ = strings.Repeat(s, n)
	_ = strings.NewReplacer("a", "b", "c", "d")
}
`
	fset := token.NewFileSet()
	af, err := parser.ParseFile(fset, "x.go", src, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	conf := types.Config{Importer: importer.Default()}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs:  map[*ast.Ident]types.Object{},
		Uses:  map[*ast.Ident]types.Object{},
	}
	if _, err = conf.Check("p", fset, []*ast.File{af}, info); err != nil {
		t.Fatalf("typecheck: %v", err)
	}
	tr, err := newTranslator(af, info)
	if err != nil {
		t.Fatal(err)
	}
	var calls []*ast.CallExpr
	ast.Inspect(af, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok {
			calls = append(calls, c)
		}
		return true
	})
	repeat, ok, err := tr.stdlibCall(calls[0])
	if !ok || err != nil {
		t.Fatalf("Repeat: ok=%v err=%v", ok, err)
	}
	if len(repeat.ParamTypes) != 2 ||
		repeat.ParamTypes[0].NodeKind() != "StringType" ||
		repeat.ParamTypes[1].NodeKind() != "IntType" {
		t.Fatalf("Repeat ParamTypes = %#v", repeat.ParamTypes)
	}
	repl, ok, err := tr.stdlibCall(calls[1])
	if !ok || err != nil {
		t.Fatalf("NewReplacer: ok=%v err=%v", ok, err)
	}
	if len(repl.ParamTypes) != 4 {
		t.Fatalf("NewReplacer ParamTypes = %#v", repl.ParamTypes)
	}
	for i, pt := range repl.ParamTypes {
		if pt == nil || pt.NodeKind() != "StringType" {
			t.Errorf("NewReplacer ParamTypes[%d] = %#v, want StringType", i, pt)
		}
	}
	if got := tr.stdlibParamTypes(&ast.Ident{Name: "nowhere"}, 1); got != nil {
		t.Errorf("no signature: got %#v, want nil", got)
	}
}

// TestNumericConvert: `T(x)` to an integer kind, byte or float64 is an
// *ir.Convert carrying both Go types; a constant conversion folds to a
// literal; other conversions and calls are left alone.
func TestNumericConvert(t *testing.T) {
	t.Parallel()
	src := `package p

type Name string

func g(int) int { return 0 }

func f(x int, s string) {
	_ = int8(x)
	_ = uint64(x)
	_ = byte(x)
	_ = float64(x)
	_ = int32(7)
	_ = Name(s)
	_ = g(x)
	var r rune = 'a'
	_ = r
}
`
	fset := token.NewFileSet()
	af, err := parser.ParseFile(fset, "x.go", src, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	conf := types.Config{Importer: importer.Default()}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs:  map[*ast.Ident]types.Object{},
		Uses:  map[*ast.Ident]types.Object{},
	}
	if _, err = conf.Check("p", fset, []*ast.File{af}, info); err != nil {
		t.Fatalf("typecheck: %v", err)
	}
	tr, err := newTranslator(af, info)
	if err != nil {
		t.Fatal(err)
	}
	var calls []*ast.CallExpr
	ast.Inspect(af, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok {
			calls = append(calls, c)
		}
		return true
	})
	want := []string{"int8", "uint64", "ByteType", "Float64Type"}
	for i, w := range want {
		cv, ok, err := tr.tryNumericConvert(calls[i])
		if !ok || err != nil {
			t.Fatalf("call %d: ok=%v err=%v", i, ok, err)
		}
		got := cv.To.NodeKind()
		if it, isInt := cv.To.(*ir.IntType); isInt {
			got = it.Kind
		}
		if got != w || cv.From.NodeKind() != "IntType" {
			t.Errorf("call %d: To %s From %s, want %s from int", i, got, cv.From.NodeKind(), w)
		}
	}
	if lit, err := tr.transExpr(calls[4]); err != nil || lit.(*ir.Lit).Value != "7" {
		t.Errorf("int32(7): %#v, %v", lit, err)
	}
	for _, c := range calls[5:] {
		if _, ok, _ := tr.tryNumericConvert(c); ok {
			t.Errorf("%T lowered as a numeric conversion", c.Fun)
		}
	}
	if _, ok, _ := (&translator{}).tryNumericConvert(calls[0]); ok {
		t.Error("converted without types.Info")
	}
	if got := tr.goOneToIR(types.Typ[types.Uintptr]); got.(*ir.IntType).Kind != "uintptr" {
		t.Errorf("uintptr -> %#v", got)
	}
	if got := tr.goOneToIR(types.Universe.Lookup("rune").Type()); got.(*ir.IntType).Kind != "int32" {
		t.Errorf("rune -> %#v", got)
	}
}

// TestCharLiterals: a rune literal is its code point as an integer
// literal; in a byte context it is wrapped in a byte conversion; and
// string(r) of an integer is a Convert to string. Without types.Info
// the literal is still decoded.
func TestCharLiterals(t *testing.T) {
	t.Parallel()
	src := `package p

func f(b byte, n int) {
	_ = 'é'
	_ = b == '\n'
	_ = string(rune(n))
	_ = string(n)
}
`
	fset := token.NewFileSet()
	af, err := parser.ParseFile(fset, "x.go", src, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	conf := types.Config{Importer: importer.Default(), Error: func(error) {}}
	info := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{},
		Defs:  map[*ast.Ident]types.Object{},
		Uses:  map[*ast.Ident]types.Object{},
	}
	_, _ = conf.Check("p", fset, []*ast.File{af}, info)
	tr, err := newTranslator(af, info)
	if err != nil {
		t.Fatal(err)
	}
	var lits []*ast.BasicLit
	var calls []*ast.CallExpr
	ast.Inspect(af, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.BasicLit:
			lits = append(lits, n)
		case *ast.CallExpr:
			calls = append(calls, n)
		}
		return true
	})
	e, err := tr.transBasicLit(lits[0])
	if err != nil || e.(*ir.Lit).Value != "233" {
		t.Errorf("'é' = %#v, %v", e, err)
	}
	nl, err := tr.transBasicLit(lits[1])
	if err != nil {
		t.Fatal(err)
	}
	if cv, ok := nl.(*ir.Convert); !ok || cv.To.NodeKind() != "ByteType" || cv.X.(*ir.Lit).Value != "10" {
		t.Errorf("byte '\\n' = %#v", nl)
	}
	if cv, ok, _ := tr.tryNumericConvert(calls[0]); !ok || cv.To.NodeKind() != "StringType" {
		t.Errorf("string(rune(n)) = %#v, %v", cv, ok)
	}
	if plain, err := (&translator{}).transBasicLit(lits[0]); err != nil || plain.(*ir.Lit).Value != "233" {
		t.Errorf("no types.Info: %#v, %v", plain, err)
	}
	if _, err := (&translator{}).transBasicLit(&ast.BasicLit{Kind: token.CHAR, Value: `'ab'`}); err == nil {
		t.Error("a malformed rune literal was accepted")
	}
}
