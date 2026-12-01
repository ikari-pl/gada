package emit

import (
	"bytes"
	"strings"
	"testing"

	"github.com/gada-lang/gada/compiler/internal/ir"
)

// strSlice is []string in IR.
func strSlice() *ir.SliceType { return &ir.SliceType{Elem: &ir.StringType{}} }

// emitMain runs Package over a main (with the given imports) and
// returns the output with whitespace flattened (survives the 80-col
// wrapper).
func emitMain(t *testing.T, imports []string, body ...ir.Stmt) string {
	t.Helper()
	pkg := &ir.Package{Name: "p", Files: []*ir.File{
		{Name: "x.go", Imports: imports, Decls: []ir.Decl{funcMain(body...)}},
	}}
	var buf bytes.Buffer
	if err := Package(pkg, &buf); err != nil {
		t.Fatalf("emit: %v", err)
	}
	checkHiddenNames(t, "x.adb", buf.String())
	return flattenSpaces(buf.String())
}

// TestStdlibOutCallEmit pins the 2-LHS (T, error) out-call lowering:
// bare decls in the declarative region, the call statement first in
// the body, and dependent := initialisers deferred after it in source
// order.
func TestStdlibOutCallEmit(t *testing.T) {
	t.Parallel()
	out := emitMain(t, []string{"os"},
		&ir.Assign{
			LHS:    []ir.Expr{idn("data"), idn("err")},
			Define: true,
			RHS: []ir.Expr{&ir.Call{
				Fun:  &ir.Selector{X: idn("os"), Sel: "ReadFile"},
				Args: []ir.Expr{&ir.Lit{Kind: ir.LitString, Value: `"f.txt"`}},
				ResultTypes: []ir.Type{
					&ir.SliceType{Elem: &ir.ByteType{}},
					&ir.ErrorType{},
				},
			}},
		},
		&ir.Assign{
			LHS:    []ir.Expr{idn("text")},
			Define: true,
			RHS: []ir.Expr{&ir.BuiltinCall{
				Name: "string",
				Args: []ir.Expr{idn("data")},
			}},
		},
		&ir.If{
			Cond: &ir.BinOp{Op: "!=", X: idn("err"), Y: &ir.Lit{Kind: ir.LitNil}},
			Then: []ir.Stmt{&ir.Return{}},
		},
	)
	for _, want := range []string{
		"Data : Gada.Std.Bytes.Byte_Slice := Gada.Std.Bytes.Byte_Vectors.Empty;",
		"Err : Gada.Std.Errors.Error_Access;",
		`Text : Ada.Strings.Unbounded.Unbounded_String := Ada.Strings.Unbounded.To_Unbounded_String ("");`,
		`Text := Ada.Strings.Unbounded.To_Unbounded_String (Gada.Std.Bytes.To_String (Data));`,
		`Gada.Std.OS.Read_File ("f.txt", Data, Err);`,
		"if Err /= null then",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	// Source order: the out-call must precede the deferred init.
	if strings.Index(out, "Read_File (") > strings.Index(out, "Text :=") {
		t.Errorf("out-call must be drained before dependent inits:\n%s", out)
	}
}

// TestStringSliceEmit pins the []string → String_Vectors lowering:
// index reads wrap in To_String, assigns use Replace_Element with
// To_Unbounded_String, len wraps in Integer, and the var decl uses
// the String_Slice subtype.
func TestStringSliceEmit(t *testing.T) {
	t.Parallel()
	out := emitMain(t, []string{"strings"},
		&ir.Assign{
			LHS:    []ir.Expr{idn("words")},
			Define: true,
			RHS: []ir.Expr{&ir.Call{
				Fun:         &ir.Selector{X: idn("strings"), Sel: "Fields"},
				Args:        []ir.Expr{idn("text")},
				ResultTypes: []ir.Type{strSlice()},
			}},
		},
		&ir.Assign{
			LHS:    []ir.Expr{idn("n")},
			Define: true,
			RHS:    []ir.Expr{&ir.BuiltinCall{Name: "len", Args: []ir.Expr{idn("words")}}},
		},
		&ir.Assign{
			LHS:    []ir.Expr{idn("w")},
			Define: true,
			RHS:    []ir.Expr{&ir.IndexExpr{X: idn("words"), Index: litInt("0")}},
		},
		&ir.Assign{
			LHS: []ir.Expr{&ir.IndexExpr{X: idn("words"), Index: litInt("0")}},
			RHS: []ir.Expr{idn("w")},
		},
	)
	for _, want := range []string{
		"Words : Gada.Std.Strings.String_Slice := Gada.Std.Strings.Fields (Text);",
		"N : Gada.Core.Ints.Int := Gada.Core.Ints.Int (Gada.Std.Strings.String_Vectors.Length (Words));",
		"W : Ada.Strings.Unbounded.Unbounded_String := Ada.Strings.Unbounded.To_Unbounded_String (Ada.Strings.Unbounded.To_String (Gada.Std.Strings.String_Vectors.Element (Words, 0 + 1)));",
		"Gada.Std.Strings.String_Vectors.Replace_Element (Words, 0 + 1, Ada.Strings.Unbounded.To_Unbounded_String (Ada.Strings.Unbounded.To_String (W)));",
		"with Ada.Strings.Unbounded;",
		"with Gada.Std.Strings;",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

// TestStringSliceVectorBuiltinsRejected pins the loud failures for
// cap/append on vector-backed slices and non-empty []string literals.
func TestStringSliceVectorBuiltinsRejected(t *testing.T) {
	t.Parallel()
	mk := func(rhs ir.Expr) *ir.Package {
		return &ir.Package{Name: "p", Files: []*ir.File{
			{Name: "x.go", Imports: []string{"strings"}, Decls: []ir.Decl{funcMain(
				&ir.Assign{
					LHS: []ir.Expr{idn("words")}, Define: true,
					RHS: []ir.Expr{&ir.Call{
						Fun:         &ir.Selector{X: idn("strings"), Sel: "Fields"},
						Args:        []ir.Expr{idn("text")},
						ResultTypes: []ir.Type{strSlice()},
					}},
				},
				&ir.Assign{
					LHS: []ir.Expr{idn("x")}, Define: true, RHS: []ir.Expr{rhs},
				},
			)}},
		}}
	}
	cases := []struct {
		name string
		rhs  ir.Expr
		want string
	}{
		{"cap", &ir.BuiltinCall{Name: "cap", Args: []ir.Expr{idn("words")}}, "cap on a []string/[]byte vector"},
		{"append", &ir.BuiltinCall{Name: "append", Args: []ir.Expr{idn("words"), idn("w")}}, "append on a []string/[]byte vector"},
		{"lit", &ir.SliceLit{Elem: &ir.StringType{}, Elems: []ir.Expr{
			&ir.Lit{Kind: ir.LitString, Value: `"a"`},
		}}, "composite literal of []string/[]byte not supported"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			err := Package(mk(tc.rhs), &buf)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want substring %q", err, tc.want)
			}
		})
	}
}

// TestRefsDeferred pins the transitive deferral detection.
func TestRefsDeferred(t *testing.T) {
	t.Parallel()
	e := newEmitter("p", &ir.File{})
	e.deferredDecls = map[string]bool{"data": true}
	if !e.refsDeferred(idn("data")) {
		t.Error("direct ident should be deferred")
	}
	if !e.refsDeferred(&ir.BinOp{Op: "+", X: idn("n"), Y: idn("data")}) {
		t.Error("nested binop should be deferred")
	}
	if !e.refsDeferred(&ir.Call{Fun: idn("f"), Args: []ir.Expr{
		&ir.IndexExpr{X: idn("data"), Index: litInt("0")},
	}}) {
		t.Error("call arg referencing deferred should defer")
	}
	if e.refsDeferred(&ir.BinOp{Op: "+", X: idn("n"), Y: litInt("1")}) {
		t.Error("no deferred names → not deferred")
	}
	if e.refsDeferred(nil) {
		t.Error("nil expr → not deferred")
	}
}

// TestErrorTypeName pins ErrorType/ByteType typeName mappings.
func TestErrorTypeName(t *testing.T) {
	t.Parallel()
	e := newEmitter("p", &ir.File{})
	if got, _ := e.typeName(&ir.ErrorType{}); got != "Gada.Std.Errors.Error_Access" {
		t.Errorf("ErrorType typeName = %q", got)
	}
	if got, _ := e.typeName(&ir.ByteType{}); got != "Character" {
		t.Errorf("ByteType typeName = %q", got)
	}
	if got, _ := e.typeName(&ir.SliceType{Elem: &ir.ByteType{}}); got != "Gada.Std.Bytes.Byte_Slice" {
		t.Errorf("[]byte typeName = %q", got)
	}
}

// TestStdlibEdgeBranches covers the remaining error/edge arms of the
// new emit paths: out-call with a non-ident LHS, refsDeferred over all
// node kinds, sliceElemForExpr on non-idents, and append of an unknown
// slice type.
func TestStdlibEdgeBranches(t *testing.T) {
	t.Parallel()

	// Out-call with a non-ident LHS fails loudly.
	var buf bytes.Buffer
	err := Package(&ir.Package{Name: "p", Files: []*ir.File{
		{Name: "x.go", Imports: []string{"os"}, Decls: []ir.Decl{funcMain(
			&ir.Assign{
				LHS:    []ir.Expr{&ir.IndexExpr{X: idn("a"), Index: litInt("0")}, idn("err")},
				Define: true,
				RHS: []ir.Expr{&ir.Call{
					Fun:  &ir.Selector{X: idn("os"), Sel: "ReadFile"},
					Args: []ir.Expr{idn("p")},
					ResultTypes: []ir.Type{
						&ir.SliceType{Elem: &ir.ByteType{}},
						&ir.ErrorType{},
					},
				}},
			},
		)}},
	}}, &buf)
	if err == nil || !strings.Contains(err.Error(), "plain identifiers") {
		t.Fatalf("non-ident out-call LHS: err = %v", err)
	}

	// refsDeferred over every node kind.
	e := newEmitter("p", &ir.File{})
	e.deferredDecls = map[string]bool{"d": true}
	deep := []ir.Expr{
		&ir.UnaryOp{Op: "-", X: idn("d")},
		&ir.Selector{X: idn("d"), Sel: "F"},
		&ir.SliceLit{Elem: &ir.IntType{}, Elems: []ir.Expr{idn("d")}},
		&ir.MapLit{Key: &ir.IntType{}, Value: &ir.IntType{}, Entries: []*ir.MapEntry{
			{Key: litInt("1"), Value: idn("d")},
		}},
		&ir.StructLit{TypeName: "S", Fields: []*ir.StructLitField{{Name: "F", Value: idn("d")}}},
		&ir.MakeChan{Elem: &ir.IntType{}, Capacity: idn("d")},
		&ir.TypeAssert{X: idn("d"), Type: &ir.IntType{}},
		&ir.SliceExpr{X: idn("d"), Low: litInt("0"), High: idn("d")},
		&ir.ChanRecv{Chan: idn("d")},
	}
	for i, x := range deep {
		if !e.refsDeferred(x) {
			t.Errorf("refsDeferred(deep[%d] %T) = false, want true", i, x)
		}
	}

	// sliceElemForExpr: non-ident and non-slice misses.
	if _, ok := e.sliceElemForExpr(litInt("1")); ok {
		t.Error("lit arg should miss")
	}
	e.localTypes = map[string]ir.Type{"n": &ir.IntType{}}
	if _, ok := e.sliceElemForExpr(idn("n")); ok {
		t.Error("int-typed ident should miss")
	}

	// append of an unknown slice type fails at decl inference.
	buf.Reset()
	err = Package(wrapPkg(funcMain(
		&ir.Assign{LHS: []ir.Expr{idn("x")}, Define: true,
			RHS: []ir.Expr{&ir.BuiltinCall{Name: "append", Args: []ir.Expr{idn("u"), idn("v")}}}},
	)), &buf)
	if err == nil || !strings.Contains(err.Error(), "append of unknown slice") {
		t.Fatalf("append unknown: err = %v", err)
	}
}

// TestBuiltinAndInferErrorArms covers the error arms of the builtin
// dispatcher and decl-type inference that the happy-path tests miss.
func TestBuiltinAndInferErrorArms(t *testing.T) {
	t.Parallel()
	e := newEmitter("p", &ir.File{})
	e.localTypes = map[string]ir.Type{"b": &ir.SliceType{Elem: &ir.ByteType{}}}

	errCases := []struct {
		name string
		call *ir.BuiltinCall
		want string
	}{
		{"string arity", &ir.BuiltinCall{Name: "string", Args: []ir.Expr{idn("a"), idn("b")}}, "string() takes exactly 1 arg"},
		{"string non-byte", &ir.BuiltinCall{Name: "string", Args: []ir.Expr{idn("n")}}, "supported only for []byte"},
		{"len arity", &ir.BuiltinCall{Name: "len", Args: []ir.Expr{idn("s"), idn("s")}}, "len takes exactly 1 arg"},
		{"cap arity", &ir.BuiltinCall{Name: "cap", Args: []ir.Expr{idn("s"), idn("s")}}, "cap takes exactly 1 arg"},
		{"append arity", &ir.BuiltinCall{Name: "append", Args: []ir.Expr{idn("s")}}, "append-of-N"},
		{"delete arity", &ir.BuiltinCall{Name: "delete", Args: []ir.Expr{idn("m")}}, "delete takes exactly 2 args"},
		{"recover args", &ir.BuiltinCall{Name: "recover", Args: []ir.Expr{idn("x")}}, "recover takes no args"},
		{"panic expr", &ir.BuiltinCall{Name: "panic", Args: []ir.Expr{idn("x")}}, "panic in expression position"},
		{"unknown", &ir.BuiltinCall{Name: "copy", Args: []ir.Expr{idn("x")}}, "not supported"},
	}
	for _, tc := range errCases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := newEmitter("p", &ir.File{})
			e.localTypes = map[string]ir.Type{
				"b": &ir.SliceType{Elem: &ir.ByteType{}},
				"s": &ir.SliceType{Elem: &ir.IntType{}},
				"m": &ir.MapType{Key: &ir.IntType{}, Value: &ir.IntType{}},
				"n": &ir.IntType{},
			}
			got := e.emitBuiltinCall(tc.call)
			if e.err == nil || !strings.Contains(e.err.Error(), tc.want) {
				t.Fatalf("err = %v (got %q), want substring %q", e.err, got, tc.want)
			}
		})
	}

	// inferDeclType error arms.
	if _, err := e.inferDeclType(&ir.Call{}); err == nil {
		t.Error("Call without ResultTypes should fail")
	}
	if _, err := e.inferDeclType(&ir.IndexExpr{X: idn("unknown")}); err == nil {
		t.Error("IndexExpr of unknown slice should fail")
	}
	if _, err := e.inferDeclType(&ir.BuiltinCall{Name: "copy"}); err == nil {
		t.Error("unknown builtin should fail")
	}
}

// TestDeclInitHelpers pins the bare-decl initializer rules:
// vector-backed slices get their empty vector, String gets "", others
// get none.
func TestDeclInitHelpers(t *testing.T) {
	t.Parallel()
	if got := vectorEmptyInit(&ir.SliceType{Elem: &ir.StringType{}}); got != "Gada.Std.Strings.String_Vectors.Empty" {
		t.Errorf("vectorEmptyInit([]string) = %q", got)
	}
	if got := vectorEmptyInit(&ir.SliceType{Elem: &ir.ByteType{}}); got != "Gada.Std.Bytes.Byte_Vectors.Empty" {
		t.Errorf("vectorEmptyInit([]byte) = %q", got)
	}
	if got := vectorEmptyInit(&ir.SliceType{Elem: &ir.IntType{}}); got != "" {
		t.Errorf("vectorEmptyInit([]int) = %q, want empty", got)
	}
	if got := declInit(&ir.StringType{}); got != "" {
		t.Errorf("declInit(string) = %q (string locals are Unbounded_String; handled by emitVarDecl)", got)
	}
	if got := declInit(&ir.IntType{}); got != "" {
		t.Errorf("declInit(int) = %q, want empty", got)
	}
	e := newEmitter("p", &ir.File{})
	if got := e.rhsIRType(&ir.BuiltinCall{Name: "string"}); got == nil || got.NodeKind() != "StringType" {
		t.Errorf("rhsIRType(string()) = %#v", got)
	}
	if got := e.rhsIRType(&ir.SliceLit{Elem: &ir.IntType{}}); got == nil || got.NodeKind() != "SliceType" {
		t.Errorf("rhsIRType(slicelit) = %#v", got)
	}
	if got := e.rhsIRType(&ir.BuiltinCall{Name: "len"}); got == nil || got.NodeKind() != "IntType" {
		t.Errorf("rhsIRType(len) = %#v", got)
	}
}

// TestRhsIRTypeMisses pins rhsIRType's nil returns for shapes without
// a statically known type.
func TestRhsIRTypeMisses(t *testing.T) {
	t.Parallel()
	e := newEmitter("p", &ir.File{})
	if got := e.rhsIRType(&ir.Call{}); got != nil {
		t.Errorf("rhsIRType(call no results) = %#v, want nil", got)
	}
	if got := e.rhsIRType(&ir.IndexExpr{X: idn("unknown")}); got != nil {
		t.Errorf("rhsIRType(index of unknown) = %#v, want nil", got)
	}
	if got := e.rhsIRType(&ir.BuiltinCall{Name: "panic"}); got != nil {
		t.Errorf("rhsIRType(panic) = %#v, want nil", got)
	}
	if _, ok := e.rhsIRType(&ir.BuiltinCall{Name: "recover"}).(*ir.AnyType); !ok {
		t.Errorf("rhsIRType(recover) is not `any`")
	}
	// Out-call decl with a nil result type fails loudly.
	var buf bytes.Buffer
	err := Package(&ir.Package{Name: "p", Files: []*ir.File{
		{Name: "x.go", Imports: []string{"os"}, Decls: []ir.Decl{funcMain(
			&ir.Assign{
				LHS: []ir.Expr{idn("a"), idn("b")}, Define: true,
				RHS: []ir.Expr{&ir.Call{
					Fun:  &ir.Selector{X: idn("os"), Sel: "ReadFile"},
					Args: []ir.Expr{idn("p")},
					ResultTypes: []ir.Type{
						&ir.SliceType{Elem: &ir.ByteType{}}, nil,
					},
				}},
			},
		)}},
	}}, &buf)
	if err == nil || !strings.Contains(err.Error(), "known result types") {
		t.Fatalf("nil result type: err = %v", err)
	}
}

// TestUnboundedStringAssignEmit pins the local-string-variable
// lowering: head `w := "a"` declares W as Unbounded_String, and a later
// `w = "b"` assigns the bare l-value (never `To_String (W) := ...`)
// with the RHS wrapped back into Unbounded_String.
func TestUnboundedStringAssignEmit(t *testing.T) {
	t.Parallel()
	out := emitMain(t, nil,
		&ir.Assign{
			LHS:    []ir.Expr{idn("w")},
			Define: true,
			RHS:    []ir.Expr{&ir.Lit{Kind: ir.LitString, Value: `"a"`}},
		},
		&ir.Assign{
			LHS: []ir.Expr{idn("w")},
			RHS: []ir.Expr{&ir.Lit{Kind: ir.LitString, Value: `"b"`}},
		},
	)
	for _, want := range []string{
		"W : Ada.Strings.Unbounded.Unbounded_String := Ada.Strings.Unbounded.To_Unbounded_String (\"a\");",
		"W := Ada.Strings.Unbounded.To_Unbounded_String (\"b\");",
		"with Ada.Strings.Unbounded;",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "To_String (W) :=") {
		t.Errorf("assignment LHS must stay a bare l-value:\n%s", out)
	}
}

// TestStdlibOutCallStringResultEmit pins the 2-LHS out-call whose first
// result is a string: the target is declared as Unbounded_String so the
// out-param write is not length-constrained.
func TestStdlibOutCallStringResultEmit(t *testing.T) {
	t.Parallel()
	out := emitMain(t, []string{"os"},
		&ir.Assign{
			LHS:    []ir.Expr{idn("s"), idn("err")},
			Define: true,
			RHS: []ir.Expr{&ir.Call{
				Fun:  &ir.Selector{X: idn("os"), Sel: "ReadFile"},
				Args: []ir.Expr{&ir.Lit{Kind: ir.LitString, Value: `"f.txt"`}},
				ResultTypes: []ir.Type{
					&ir.StringType{},
					&ir.ErrorType{},
				},
			}},
		},
	)
	for _, want := range []string{
		"S : Ada.Strings.Unbounded.Unbounded_String := Ada.Strings.Unbounded.To_Unbounded_String (\"\");",
		"Err : Gada.Std.Errors.Error_Access;",
		"Gada.Std.OS.Read_File (\"f.txt\", S, Err);",
		"with Ada.Strings.Unbounded;",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

// TestSyncImportEmit pins the Phase 6 `sync` import mapping: the
// with-clause and a qualified call lower through goNameToAdaMember.
func TestSyncImportEmit(t *testing.T) {
	t.Parallel()
	out := emitMain(t, []string{"sync"},
		&ir.Call{
			Fun:  &ir.Selector{X: idn("sync"), Sel: "NewCond"},
			Args: []ir.Expr{&ir.Lit{Kind: ir.LitNil}},
		},
	)
	for _, want := range []string{
		"with Gada.Std.Sync;",
		"Gada.Std.Sync.New_Cond (null);",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

// TestTimeImportEmit pins the Phase 6 `time` import mapping.
func TestTimeImportEmit(t *testing.T) {
	t.Parallel()
	out := emitMain(t, []string{"time"},
		&ir.Call{
			Fun:  &ir.Selector{X: idn("time"), Sel: "NewTimer"},
			Args: []ir.Expr{litInt("5_000_000_000")},
		},
	)
	for _, want := range []string{
		"with Gada.Std.Time;",
		"Gada.Std.Time.New_Timer (",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

// TestRuntimeImportEmit pins the Phase 6 `runtime` import mapping.
func TestRuntimeImportEmit(t *testing.T) {
	t.Parallel()
	out := emitMain(t, []string{"runtime"},
		&ir.Call{
			Fun:  &ir.Selector{X: idn("runtime"), Sel: "NumGoroutine"},
			Args: nil,
		},
	)
	for _, want := range []string{
		"with Gada.Std.Runtime;",
		"Gada.Std.Runtime.Num_Goroutine",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

// TestRuntimeGoschedGomaxprocsEmit pins the mechanical member mapping
// for runtime.Gosched / runtime.GOMAXPROCS (regression: the runtime
// declared Go_Sched / Go_Max_Procs, so the emitted calls did not
// resolve). goNameToAdaMember leaves both names unchanged.
func TestRuntimeGoschedGomaxprocsEmit(t *testing.T) {
	t.Parallel()
	out := emitMain(t, []string{"runtime"},
		&ir.Assign{
			LHS:    []ir.Expr{idn("p")},
			Define: true,
			RHS: []ir.Expr{&ir.Call{
				Fun:         &ir.Selector{X: idn("runtime"), Sel: "GOMAXPROCS"},
				Args:        []ir.Expr{litInt("2")},
				ResultTypes: []ir.Type{&ir.IntType{}},
			}},
		},
		&ir.Call{Fun: &ir.Selector{X: idn("runtime"), Sel: "Gosched"}},
	)
	for _, want := range []string{
		"Gada.Std.Runtime.Gosched;",
		"Gada.Std.Runtime.GOMAXPROCS (2)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

// TestTimeChanImportEmit pins the Phase 6 `chan time.Time` mapping:
// `timer := time.After(...)` declares a Gada.Std.Time.Time_Channels
// channel and no per-file Channels_Of_Time instantiation is emitted.
func TestTimeChanImportEmit(t *testing.T) {
	t.Parallel()
	out := emitMain(t, []string{"time"},
		&ir.Assign{
			LHS:    []ir.Expr{idn("timer")},
			Define: true,
			RHS: []ir.Expr{&ir.Call{
				Fun: &ir.Selector{X: idn("time"), Sel: "After"},
				Args: []ir.Expr{&ir.BinOp{
					Op: "*",
					X:  litInt("200"),
					Y:  &ir.Selector{X: idn("time"), Sel: "Millisecond"},
				}},
				ResultTypes: []ir.Type{
					&ir.ChanType{Elem: &ir.NamedType{Name: "Time"}},
				},
			}},
		},
	)
	for _, want := range []string{
		"with Gada.Std.Time; use type Gada.Std.Time.Duration;",
		"Gada.Std.Time.Time_Channels.Channel",
		"Gada.Std.Time.After (200 * Gada.Std.Time.Millisecond)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Channels_Of_Time") {
		t.Errorf("must not instantiate Channels_Of_Time:\n%s", out)
	}
}

// TestSyncMutexVarEmit pins the Phase 6 `var mu sync.Mutex` +
// `mu.Lock()` lowering: a bare `Mu : Gada.Std.Sync.Mutex;` declaration
// (via ir.ZeroVal) and protected dot-calls `Mu.Lock;` / `Mu.Unlock;`.
func TestSyncMutexVarEmit(t *testing.T) {
	t.Parallel()
	out := emitMain(t, []string{"sync"},
		&ir.Assign{
			LHS:    []ir.Expr{idn("mu")},
			Define: true,
			RHS:    []ir.Expr{&ir.ZeroVal{Type: &ir.NamedType{Name: "Mutex"}}},
		},
		&ir.Call{Fun: &ir.Selector{X: idn("mu"), Sel: "Lock"}},
		&ir.Call{Fun: &ir.Selector{X: idn("mu"), Sel: "Unlock"}},
	)
	for _, want := range []string{
		"with Gada.Std.Sync;",
		"Mu : Gada.Std.Sync.Mutex;",
		"Mu.Lock;",
		"Mu.Unlock;",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

// TestLenOsArgsEmit pins the `len(os.Args)` special case: it lowers to
// String_Vectors.Length over Gada.Std.OS.Args (a String_Slice).
func TestLenOsArgsEmit(t *testing.T) {
	t.Parallel()
	out := emitMain(t, []string{"os"},
		&ir.Assign{
			LHS:    []ir.Expr{idn("argc")},
			Define: true,
			RHS: []ir.Expr{&ir.BuiltinCall{
				Name: "len",
				Args: []ir.Expr{&ir.Selector{X: idn("os"), Sel: "Args"}},
			}},
		},
	)
	want := "Gada.Core.Ints.Int (Gada.Std.Strings.String_Vectors.Length (Gada.Std.OS.Args))"
	if !strings.Contains(out, want) {
		t.Errorf("missing %q in:\n%s", want, out)
	}
}

// TestLenOsArgsInIfCond pins that len(os.Args) in ANY expression
// position (here an if-condition) pulls in `with Gada.Std.Strings;`.
func TestLenOsArgsInIfCond(t *testing.T) {
	t.Parallel()
	out := emitMain(t, []string{"os"},
		&ir.If{
			Cond: &ir.BinOp{
				Op: ">",
				X: &ir.BuiltinCall{
					Name: "len",
					Args: []ir.Expr{&ir.Selector{X: idn("os"), Sel: "Args"}},
				},
				Y: litInt("1"),
			},
			Then: []ir.Stmt{&ir.Return{}},
		},
	)
	if !strings.Contains(out, "with Gada.Std.Strings;") {
		t.Errorf("missing with Gada.Std.Strings; in:\n%s", out)
	}
	want := "Gada.Core.Ints.Int (Gada.Std.Strings.String_Vectors.Length (Gada.Std.OS.Args))"
	if !strings.Contains(out, want) {
		t.Errorf("missing %q in:\n%s", want, out)
	}
}

// TestBareRecvStmt pins that a bare `<-c` statement lowers to a real
// Receive block (value discarded), not a `null;` no-op.
func TestBareRecvStmt(t *testing.T) {
	t.Parallel()
	out := emitMain(t, nil,
		&ir.Assign{
			LHS:    []ir.Expr{idn("c")},
			Define: true,
			RHS:    []ir.Expr{&ir.MakeChan{Elem: &ir.IntType{}, Capacity: litInt("1")}},
		},
		&ir.ExprStmt{X: &ir.ChanRecv{Chan: idn("c")}},
	)
	want := "Channels_Of_Int.Receive (C, Gada_V, Gada_OK);"
	if !strings.Contains(out, want) {
		t.Errorf("missing %q in:\n%s", want, out)
	}
}

// TestBareRecvTimeChan pins that a bare `<-timer` on a `chan time.Time`
// (which rides Gada.Std.Time.Time_Channels, a Boolean-element channel)
// declares the discard variable as Boolean — not Time — so the emitted
// Receive call type-checks against the runtime package.
func TestBareRecvTimeChan(t *testing.T) {
	t.Parallel()
	out := emitMain(t, []string{"time"},
		&ir.Assign{
			LHS:    []ir.Expr{idn("timer")},
			Define: true,
			RHS:    []ir.Expr{&ir.MakeChan{Elem: &ir.NamedType{Name: "Time"}}},
		},
		&ir.ExprStmt{X: &ir.ChanRecv{Chan: idn("timer")}},
	)
	if !strings.Contains(out, "V : Boolean;") {
		t.Errorf("missing Boolean discard decl in:\n%s", out)
	}
	want := "Gada.Std.Time.Time_Channels.Receive (Timer, Gada_V, Gada_OK);"
	if !strings.Contains(out, want) {
		t.Errorf("missing %q in:\n%s", want, out)
	}
}

// TestNetDialAndMethodCalls pins the Phase 7 net lowering:
// `conn, err := net.Dial("tcp", addr)` is a 2-LHS out-call declaring
// `Conn : Gada.Std.Net.Conn;`, `n, err2 := conn.Read(buf)` lowers to the
// protected dot-call `Conn.all.Read (Buf, N, Err2);`, statement method
// calls lower to `Conn.all.Write (Buf);` / `Conn.all.Close;`, and
// `ip.String()` on a value IP maps to `Ip.To_String`.
func TestNetDialAndMethodCalls(t *testing.T) {
	t.Parallel()
	str := func(v string) *ir.Lit {
		return &ir.Lit{Kind: ir.LitString, Value: "\"" + v + "\""}
	}
	out := emitMain(t, []string{"net"},
		&ir.Assign{
			LHS:    []ir.Expr{idn("conn"), idn("err")},
			Define: true,
			RHS: []ir.Expr{&ir.Call{
				Fun:  &ir.Selector{X: idn("net"), Sel: "Dial"},
				Args: []ir.Expr{str("tcp"), idn("addr")},
				ResultTypes: []ir.Type{
					&ir.NamedType{Name: "Conn"}, &ir.ErrorType{},
				},
			}},
		},
		&ir.Assign{
			LHS:    []ir.Expr{idn("buf")},
			Define: true,
			RHS:    []ir.Expr{&ir.MakeSlice{Elem: &ir.ByteType{}, Len: litInt("64")}},
		},
		&ir.Assign{
			LHS:    []ir.Expr{idn("n"), idn("err2")},
			Define: true,
			RHS: []ir.Expr{&ir.Call{
				Fun:  &ir.Selector{X: idn("conn"), Sel: "Read"},
				Args: []ir.Expr{idn("buf")},
				ResultTypes: []ir.Type{
					&ir.IntType{}, &ir.ErrorType{},
				},
			}},
		},
		&ir.Assign{
			LHS:    []ir.Expr{idn("ip")},
			Define: true,
			RHS: []ir.Expr{&ir.Call{
				Fun:         &ir.Selector{X: idn("net"), Sel: "ParseIP"},
				Args:        []ir.Expr{str("127.0.0.1")},
				ResultTypes: []ir.Type{&ir.NamedType{Name: "IP"}},
			}},
		},
		&ir.Assign{
			LHS:    []ir.Expr{idn("s")},
			Define: true,
			RHS: []ir.Expr{&ir.Call{
				Fun:         &ir.Selector{X: idn("ip"), Sel: "String"},
				ResultTypes: []ir.Type{&ir.StringType{}},
			}},
		},
		&ir.ExprStmt{X: &ir.Call{
			Fun:  &ir.Selector{X: idn("conn"), Sel: "Write"},
			Args: []ir.Expr{idn("buf")},
		}},
		&ir.ExprStmt{X: &ir.Call{
			Fun: &ir.Selector{X: idn("conn"), Sel: "Close"},
		}},
	)
	for _, want := range []string{
		"Gada.Std.Net.Dial (\"tcp\", Addr, Conn, Err);",
		"Conn : Gada.Std.Net.Conn;",
		"Buf : Gada.Std.Bytes.Byte_Slice := Gada.Std.Bytes.New_Bytes (64);",
		"Conn.all.Read (Buf, N, Err2);",
		"Conn.all.Write (Buf);",
		"Conn.all.Close;",
		"Ip : Gada.Std.Net.IP := Gada.Std.Net.Parse_IP (\"127.0.0.1\");",
		"Gada.Std.Net.Parse_IP (\"127.0.0.1\")",
		"Ip.To_String",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

// TestMakeSliceNonByteRejected pins that `make ([]T, N)` with a
// non-byte element fails loudly in Phase 7 rather than mis-emitting.
func TestMakeSliceNonByteRejected(t *testing.T) {
	t.Parallel()
	pkg := &ir.Package{Name: "p", Files: []*ir.File{
		{Name: "x.go", Decls: []ir.Decl{funcMain(
			&ir.Assign{
				LHS:    []ir.Expr{idn("v")},
				Define: true,
				RHS:    []ir.Expr{&ir.MakeSlice{Elem: &ir.IntType{}, Len: litInt("3")}},
			},
		)}},
	}}
	var buf bytes.Buffer
	err := Package(pkg, &buf)
	if err == nil || !strings.Contains(err.Error(), "only []byte") {
		t.Fatalf("expected loud []byte-only failure, got %v", err)
	}
}

// TestZeroValScalarZero pins Go's zero-value guarantee for
// `var n int` (and friends): the decl carries an explicit zero
// initializer, not a bare uninitialized object.
func TestZeroValScalarZero(t *testing.T) {
	t.Parallel()
	out := emitMain(t, nil,
		&ir.Assign{
			LHS:    []ir.Expr{idn("n")},
			Define: true,
			RHS:    []ir.Expr{&ir.ZeroVal{Type: &ir.IntType{}}},
		},
	)
	if !strings.Contains(out, "N : Gada.Core.Ints.Int := 0;") {
		t.Errorf("missing zero initializer in:\n%s", out)
	}
}

// TestUserTimeChanNotMisrouted pins that a LOCAL type named Time never
// gets routed to Gada.Std.Time.Time_Channels: without the time import
// `make(chan Time)` fails loudly (unsupported element type), and with
// the time import present the local type shadows the special case
// (also a loud failure, never a silent misroute).
func TestUserTimeChanNotMisrouted(t *testing.T) {
	t.Parallel()
	for _, imports := range [][]string{nil, {"time"}} {
		pkg := &ir.Package{Name: "p", Files: []*ir.File{
			{Name: "x.go", Imports: imports, Decls: []ir.Decl{
				&ir.TypeDecl{Name: "Time", Underlying: &ir.StructType{}},
				funcMain(
					&ir.Assign{
						LHS:    []ir.Expr{idn("c")},
						Define: true,
						RHS:    []ir.Expr{&ir.MakeChan{Elem: &ir.NamedType{Name: "Time"}}},
					},
				),
			}},
		}}
		var buf bytes.Buffer
		err := Package(pkg, &buf)
		if err == nil {
			t.Fatalf("imports=%v: emit succeeded, want loud error; out:\n%s", imports, buf.String())
		}
		if strings.Contains(buf.String(), "Time_Channels") {
			t.Fatalf("imports=%v: local Time misrouted to Time_Channels:\n%s", imports, buf.String())
		}
	}
}

// TestUserMutexNoSyncImport pins that a method call on a LOCAL type
// named Mutex (no sync import) does NOT take the sync dot-call path —
// it must fail loudly like any other non-dispatching method call.
func TestUserMutexNoSyncImport(t *testing.T) {
	t.Parallel()
	pkg := &ir.Package{Name: "p", Files: []*ir.File{
		{Name: "x.go", Decls: []ir.Decl{
			&ir.TypeDecl{Name: "Mutex", Underlying: &ir.StructType{}},
			funcMain(
				&ir.Assign{
					LHS:    []ir.Expr{idn("mu")},
					Define: true,
					RHS:    []ir.Expr{&ir.ZeroVal{Type: &ir.NamedType{Name: "Mutex"}}},
				},
				&ir.Call{Fun: &ir.Selector{X: idn("mu"), Sel: "Lock"}},
			),
		}},
	}}
	var buf bytes.Buffer
	err := Package(pkg, &buf)
	if err == nil {
		t.Fatalf("emit succeeded, want loud error; out:\n%s", buf.String())
	}
	if !strings.Contains(err.Error(), "dispatching") {
		t.Fatalf("wrong error: %v", err)
	}
}

// TestVarDurationZero pins `var d time.Duration`: scalar stdlib value
// type gets an explicit zero literal and the Duration use-type clause.
func TestVarDurationZero(t *testing.T) {
	t.Parallel()
	out := emitMain(t, []string{"time"},
		&ir.Assign{
			LHS:    []ir.Expr{idn("d")},
			Define: true,
			RHS:    []ir.Expr{&ir.ZeroVal{Type: &ir.NamedType{Name: "Duration"}}},
		},
	)
	for _, want := range []string{
		"D : Gada.Std.Time.Duration := 0;",
		"use type Gada.Std.Time.Duration;",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

// TestVarTimeValue pins `var t time.Time`: the struct value type
// declares bare (records default-initialise).
func TestVarTimeValue(t *testing.T) {
	t.Parallel()
	out := emitMain(t, []string{"time"},
		&ir.Assign{
			LHS:    []ir.Expr{idn("t")},
			Define: true,
			RHS:    []ir.Expr{&ir.ZeroVal{Type: &ir.NamedType{Name: "Time"}}},
		},
	)
	if !strings.Contains(out, "T : Gada.Std.Time.Time;") {
		t.Errorf("missing bare Time decl in:\n%s", out)
	}
}

// TestSyncWaitGroupArgCall pins the with-args sync dot-call shape:
// `wg.Add(1)` -> `Wg.Add (1);`.
func TestSyncWaitGroupArgCall(t *testing.T) {
	t.Parallel()
	out := emitMain(t, []string{"sync"},
		&ir.Assign{
			LHS:    []ir.Expr{idn("wg")},
			Define: true,
			RHS:    []ir.Expr{&ir.ZeroVal{Type: &ir.NamedType{Name: "WaitGroup"}}},
		},
		&ir.Call{
			Fun:  &ir.Selector{X: idn("wg"), Sel: "Add"},
			Args: []ir.Expr{litInt("1")},
		},
	)
	for _, want := range []string{
		"Wg : Gada.Std.Sync.Wait_Group;",
		"Wg.Add (1);",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

// TestBareRecvUnknownChan pins the loud failure for a bare `<-c`
// whose operand cannot be resolved to a chan type.
func TestBareRecvUnknownChan(t *testing.T) {
	t.Parallel()
	pkg := &ir.Package{Name: "p", Files: []*ir.File{
		{Name: "x.go", Decls: []ir.Decl{funcMain(
			&ir.ExprStmt{X: &ir.ChanRecv{Chan: idn("c")}},
		)}},
	}}
	var buf bytes.Buffer
	err := Package(pkg, &buf)
	if err == nil || !strings.Contains(err.Error(), "unresolvable chan") {
		t.Fatalf("want unresolvable-chan error, got %v", err)
	}
}

// TestNetByteConvMakeSliceEmptyPlainAssign pins the remaining Phase 7
// emit arms: `[]byte(s)` lowers to `Gada.Std.Bytes.To_Bytes (S)` (and
// pulls in the Bytes with-clause), `make([]byte)` without a length
// lowers to the empty vector, and a 2-LHS PLAIN assignment of a
// net-typed method out-call (`n, err = conn.Read(buf)`) emits the
// protected dot-call as a statement with the LHS as trailing
// out-params (no re-declaration).
func TestNetByteConvMakeSliceEmptyPlainAssign(t *testing.T) {
	t.Parallel()
	out := emitMain(t, []string{"net"},
		&ir.Assign{
			LHS:    []ir.Expr{idn("s")},
			Define: true,
			RHS:    []ir.Expr{&ir.Lit{Kind: ir.LitString, Value: "\"hi\""}},
		},
		&ir.Assign{
			LHS:    []ir.Expr{idn("b")},
			Define: true,
			RHS: []ir.Expr{&ir.BuiltinCall{
				Name: "bytes", Args: []ir.Expr{idn("s")},
			}},
		},
		&ir.Assign{
			LHS:    []ir.Expr{idn("e")},
			Define: true,
			RHS:    []ir.Expr{&ir.MakeSlice{Elem: &ir.ByteType{}}},
		},
		&ir.Assign{
			LHS:    []ir.Expr{idn("conn"), idn("err")},
			Define: true,
			RHS: []ir.Expr{&ir.Call{
				Fun:  &ir.Selector{X: idn("net"), Sel: "Dial"},
				Args: []ir.Expr{&ir.Lit{Kind: ir.LitString, Value: "\"tcp\""}, idn("s")},
				ResultTypes: []ir.Type{
					&ir.NamedType{Name: "Conn"}, &ir.ErrorType{},
				},
			}},
		},
		&ir.Assign{
			LHS: []ir.Expr{idn("n"), idn("err2")},
			RHS: []ir.Expr{&ir.Call{
				Fun:  &ir.Selector{X: idn("conn"), Sel: "Read"},
				Args: []ir.Expr{idn("b")},
				ResultTypes: []ir.Type{
					&ir.IntType{}, &ir.ErrorType{},
				},
			}},
		},
	)
	for _, want := range []string{
		"with Gada.Std.Bytes;",
		"B : Gada.Std.Bytes.Byte_Slice := Gada.Std.Bytes.To_Bytes (Ada.Strings.Unbounded.To_String (S));",
		"E : Gada.Std.Bytes.Byte_Slice := Gada.Std.Bytes.Byte_Vectors.Empty_Vector;",
		"Conn.all.Read (B, N, Err2);",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	// The plain 2-LHS assign must NOT re-declare N/Err2.
	if strings.Contains(out, "N : ") {
		t.Errorf("plain assign re-declared N:\n%s", out)
	}
}

// TestNetMethodCallDeclineArms pins that netMethodCall declines (and
// the generic dispatching-call error fires) when: the prefix is not
// an identifier, the local is not a net type, or a local type shadows
// the net type name — with the net import present in all three.
func TestNetMethodCallDeclineArms(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		decls      []ir.Decl
		stmt       ir.Stmt
		needsLocal bool
	}{
		{
			name: "non-ident prefix",
			stmt: &ir.ExprStmt{X: &ir.Call{
				Fun: &ir.Selector{
					X:   &ir.Selector{X: idn("a"), Sel: "b"},
					Sel: "Close",
				},
			}},
		},
		{
			name: "non-net local type",
			decls: []ir.Decl{
				&ir.TypeDecl{Name: "Time", Underlying: &ir.StructType{}},
			},
			stmt: &ir.ExprStmt{X: &ir.Call{
				Fun: &ir.Selector{X: idn("t"), Sel: "Unix"},
			}},
			needsLocal: true,
		},
		{
			name: "shadowed net type name",
			decls: []ir.Decl{
				&ir.TypeDecl{Name: "Conn", Underlying: &ir.StructType{}},
			},
			stmt: &ir.ExprStmt{X: &ir.Call{
				Fun:  &ir.Selector{X: idn("c"), Sel: "Read"},
				Args: []ir.Expr{idn("b")},
			}},
			needsLocal: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var body []ir.Stmt
			if tc.needsLocal {
				body = append(body, &ir.Assign{
					LHS:    []ir.Expr{varNameFor(tc.name)},
					Define: true,
					RHS: []ir.Expr{&ir.ZeroVal{
						Type: &ir.NamedType{Name: typeNameFor(tc.name)},
					}},
				})
			}
			body = append(body, tc.stmt)
			decls := append([]ir.Decl{}, tc.decls...)
			decls = append(decls, funcMain(body...))
			pkg := &ir.Package{Name: "p", Files: []*ir.File{
				{Name: "x.go", Imports: []string{"net"}, Decls: decls},
			}}
			var buf bytes.Buffer
			err := Package(pkg, &buf)
			if err == nil {
				t.Fatalf("emit succeeded, want loud dispatching error; out:\n%s",
					buf.String())
			}
			if !strings.Contains(err.Error(), "dispatching") {
				t.Fatalf("wrong error: %v", err)
			}
			if strings.Contains(buf.String(), ".all.") {
				t.Fatalf("declined selector was misrouted to a protected dot-call:\n%s",
					buf.String())
			}
		})
	}
}

// varNameFor/typeNameFor map a decline-arm case to the local variable
// and type it declares (the non-ident-prefix case needs no local).
func varNameFor(caseName string) *ir.Ident {
	switch caseName {
	case "non-net local type":
		return idn("t")
	case "shadowed net type name":
		return idn("c")
	}
	return idn("x")
}

// typeNameFor is the declared type behind varNameFor.
func typeNameFor(caseName string) string {
	switch caseName {
	case "non-net local type":
		return "Time"
	case "shadowed net type name":
		return "Conn"
	}
	return "T"
}

// TestJsonMarshalUnmarshal pins the Phase 7 encoding/json lowering:
// `data, err := json.Marshal(x)` rides the generic 2-LHS out-call path
// to `Gada.Std.Json.Marshal (X, Data, Err);` (Ada overload resolution
// picks the scalar overload by X's type), and
// `err := json.Unmarshal(data, &v)` declares only the error and queues
// `Gada.Std.Json.Unmarshal (Data, V, Err);` at the top of the body.
// The bare statement form wraps the call in a block with a local Err.
func TestJsonMarshalUnmarshal(t *testing.T) {
	t.Parallel()
	out := emitMain(t, []string{"encoding/json"},
		&ir.Assign{
			LHS:    []ir.Expr{idn("data"), idn("err")},
			Define: true,
			RHS: []ir.Expr{&ir.Call{
				Fun:  &ir.Selector{X: idn("json"), Sel: "Marshal"},
				Args: []ir.Expr{litInt("42")},
				ResultTypes: []ir.Type{
					&ir.SliceType{Elem: &ir.ByteType{}}, &ir.ErrorType{},
				},
			}},
		},
		&ir.Assign{
			LHS:    []ir.Expr{idn("n")},
			Define: true,
			RHS:    []ir.Expr{&ir.Lit{Kind: ir.LitInt, Value: "0"}},
		},
		&ir.Assign{
			LHS:    []ir.Expr{idn("err2")},
			Define: true,
			RHS: []ir.Expr{&ir.Call{
				Fun:  &ir.Selector{X: idn("json"), Sel: "Unmarshal"},
				Args: []ir.Expr{idn("data"), idn("n")},
				ResultTypes: []ir.Type{
					&ir.ErrorType{},
				},
			}},
		},
		&ir.ExprStmt{X: &ir.Call{
			Fun:  &ir.Selector{X: idn("json"), Sel: "Unmarshal"},
			Args: []ir.Expr{idn("data"), idn("n")},
		}},
	)
	for _, want := range []string{
		"with Gada.Std.Json;",
		"Data : Gada.Std.Bytes.Byte_Slice",
		"Gada.Std.Json.Marshal (42, Data, Err);",
		"Gada.Std.Json.Unmarshal (Data, N, Err2);",
		"Err : Gada.Std.Errors.Error_Access;",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	// The Unmarshal define must NOT emit a function-call initialiser.
	if strings.Contains(out, "Err2 : Gada.Std.Errors.Error_Access := Gada.Std.Json.Unmarshal") {
		t.Errorf("unmarshal define emitted as function call:\n%s", out)
	}
}

// TestHTTPServerLowering pins the Phase 7 net/http server lowering:
// `http.HandleFunc("/echo", echo)` lowers to `Handle_Func` with the
// handler's 'Access, `http.ListenAndServe(addr, nil)` (nil stripped by
// translate) is a single-result head define whose declarative
// initialiser is `Listen_And_Serve (Addr);`, a bare `w.Write(b)` statement discards its (int, error)
// results into block locals around the protected dot-call
// `W.all.Write (B, N, Err);`, and the 2-LHS define `n, err2 :=
// w.Write(b)` passes N/Err2 straight as the out-args.
func TestHTTPServerLowering(t *testing.T) {
	t.Parallel()
	str := func(v string) *ir.Lit {
		return &ir.Lit{Kind: ir.LitString, Value: "\"" + v + "\""}
	}
	pkg := &ir.Package{Name: "p", Files: []*ir.File{
		{Name: "x.go", Imports: []string{"net/http"}, Decls: []ir.Decl{
			&ir.Function{Name: "echo", Body: []ir.Stmt{}},
			funcMain(
				&ir.Assign{
					LHS:    []ir.Expr{idn("w")},
					Define: true,
					RHS:    []ir.Expr{&ir.ZeroVal{Type: &ir.NamedType{Name: "ResponseWriter"}}},
				},
				&ir.Assign{
					LHS:    []ir.Expr{idn("b")},
					Define: true,
					RHS:    []ir.Expr{&ir.MakeSlice{Elem: &ir.ByteType{}, Len: litInt("64")}},
				},
				&ir.Assign{
					LHS:    []ir.Expr{idn("n"), idn("err2")},
					Define: true,
					RHS: []ir.Expr{&ir.Call{
						Fun:  &ir.Selector{X: idn("w"), Sel: "Write"},
						Args: []ir.Expr{idn("b")},
						ResultTypes: []ir.Type{
							&ir.IntType{}, &ir.ErrorType{},
						},
					}},
				},
				&ir.Assign{
					LHS:    []ir.Expr{idn("err")},
					Define: true,
					RHS: []ir.Expr{&ir.Call{
						Fun:  &ir.Selector{X: idn("http"), Sel: "ListenAndServe"},
						Args: []ir.Expr{str("127.0.0.1:18099")},
						ResultTypes: []ir.Type{
							&ir.ErrorType{},
						},
					}},
				},
				&ir.ExprStmt{X: &ir.Call{
					Fun:  &ir.Selector{X: idn("http"), Sel: "HandleFunc"},
					Args: []ir.Expr{str("/echo"), idn("echo")},
				}},
				&ir.ExprStmt{X: &ir.Call{
					Fun:  &ir.Selector{X: idn("w"), Sel: "Write"},
					Args: []ir.Expr{idn("b")},
					ResultTypes: []ir.Type{
						&ir.IntType{}, &ir.ErrorType{},
					},
				}},
			),
		}},
	}}
	var buf bytes.Buffer
	if err := Package(pkg, &buf); err != nil {
		t.Fatalf("emit: %v", err)
	}
	out := flattenSpaces(buf.String())
	for _, want := range []string{
		"W : Gada.Std.Http.Response_Writer",
		"Gada.Std.Http.Handle_Func (\"/echo\", Echo'Access);",
		"W.all.Write (B, Gada_N, Gada_Err);",
		"W.all.Write (B, N, Err2);",
		"Err : Gada.Std.Errors.Error_Access := Gada.Std.Http.Listen_And_Serve (\"127.0.0.1:18099\");",
		"with Gada.Std.Http;",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	// The bare-statement Write must be wrapped in a declare block that
	// owns its own N/Err discards; the 2-LHS define must NOT re-declare.
	if !strings.Contains(out, "declare Gada_N : Natural; Gada_Err : Gada.Std.Errors.Error_Access; begin W.all.Write") {
		t.Errorf("bare w.Write not wrapped in declare block:\n%s", out)
	}
}

// TestHTTPMethodCallDeclineArms pins that httpMethodCall declines (and
// the generic dispatching-call error fires) when the prefix is not an
// identifier, the local is not an http type, a local type shadows the
// http type name, or the net/http import is absent — no `.all.` may
// leak into the output in any of those cases.
func TestHTTPMethodCallDeclineArms(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		imports    []string
		decls      []ir.Decl
		stmt       ir.Stmt
		needsLocal bool
	}{
		{
			name:    "non-ident prefix",
			imports: []string{"net/http"},
			stmt: &ir.ExprStmt{X: &ir.Call{
				Fun: &ir.Selector{
					X:   &ir.Selector{X: idn("a"), Sel: "b"},
					Sel: "Write",
				},
				Args: []ir.Expr{idn("b")},
			}},
		},
		{
			name:    "non-http local type",
			imports: []string{"net/http"},
			decls: []ir.Decl{
				&ir.TypeDecl{Name: "Time", Underlying: &ir.StructType{}},
			},
			stmt: &ir.ExprStmt{X: &ir.Call{
				Fun:  &ir.Selector{X: idn("t"), Sel: "Write"},
				Args: []ir.Expr{idn("b")},
			}},
			needsLocal: true,
		},
		{
			name:    "shadowed http type name",
			imports: []string{"net/http"},
			decls: []ir.Decl{
				&ir.TypeDecl{Name: "ResponseWriter", Underlying: &ir.StructType{}},
			},
			stmt: &ir.ExprStmt{X: &ir.Call{
				Fun:  &ir.Selector{X: idn("w"), Sel: "Write"},
				Args: []ir.Expr{idn("b")},
			}},
			needsLocal: true,
		},
		{
			name:    "http not imported",
			imports: []string{"net"},
			decls: []ir.Decl{
				&ir.TypeDecl{Name: "Local", Underlying: &ir.StructType{}},
			},
			stmt: &ir.ExprStmt{X: &ir.Call{
				Fun:  &ir.Selector{X: idn("w"), Sel: "Write"},
				Args: []ir.Expr{idn("b")},
			}},
			needsLocal: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var body []ir.Stmt
			if tc.needsLocal {
				local := idn("w")
				typ := &ir.NamedType{Name: "ResponseWriter"}
				if tc.name == "non-http local type" {
					local = idn("t")
					typ = &ir.NamedType{Name: "Time"}
				}
				if tc.name == "http not imported" {
					typ = &ir.NamedType{Name: "Local"}
				}
				body = append(body, &ir.Assign{
					LHS:    []ir.Expr{local},
					Define: true,
					RHS:    []ir.Expr{&ir.ZeroVal{Type: typ}},
				})
			}
			body = append(body, tc.stmt)
			decls := append([]ir.Decl{}, tc.decls...)
			decls = append(decls, funcMain(body...))
			pkg := &ir.Package{Name: "p", Files: []*ir.File{
				{Name: "x.go", Imports: tc.imports, Decls: decls},
			}}
			var buf bytes.Buffer
			err := Package(pkg, &buf)
			if err == nil {
				t.Fatalf("emit succeeded, want loud dispatching error; out:\n%s",
					buf.String())
			}
			if !strings.Contains(err.Error(), "dispatching") {
				t.Fatalf("wrong error: %v", err)
			}
			if strings.Contains(buf.String(), ".all.") {
				t.Fatalf("declined selector was misrouted to a protected dot-call:\n%s",
					buf.String())
			}
		})
	}
}

// TestHTTPRequestPointerType pins that a `*http.Request` local declares
// as the port's access type `Gada.Std.Http.Request_Access` and that a
// field read on it lowers to the reserved-word-escaped component
// `R.Body_K` (Go field `Body` is an Ada reserved word).
func TestHTTPRequestPointerType(t *testing.T) {
	t.Parallel()
	out := emitMain(t, []string{"net/http"},
		&ir.Assign{
			LHS:    []ir.Expr{idn("r")},
			Define: true,
			RHS: []ir.Expr{&ir.ZeroVal{
				Type: &ir.PointerType{Elem: &ir.NamedType{Name: "Request"}},
			}},
		},
		&ir.Assign{
			LHS:    []ir.Expr{idn("b")},
			Define: true,
			RHS:    []ir.Expr{&ir.ZeroVal{Type: &ir.SliceType{Elem: &ir.ByteType{}}}},
		},
		&ir.Assign{
			LHS: []ir.Expr{idn("b")},
			RHS: []ir.Expr{&ir.Selector{X: idn("r"), Sel: "Body"}},
		},
	)
	for _, want := range []string{
		"R : Gada.Std.Http.Request_Access",
		"B := R.Body_K;",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

// TestHTTPClientLowering pins the Phase 7 net/http client lowering:
// `resp, err := http.Get(url)` is a 2-LHS out-call declaring
// `Resp : Gada.Std.Http.Response_Access;` and emitting
// `Gada.Std.Http.Get (Url, Resp, Err);`, `var c http.Client` declares
// the protected object `C : Gada.Std.Http.Client;`, the method define
// `resp2, err2 := c.Post(url, ct, body)` lowers to
// `C.Post (Url, Ct, Body_K, Resp2, Err2);` (no `.all` — Client is a
// protected object, not an access type), `resp.StatusCode` reads the
// record component, and `string(resp.Body)` lowers to To_String over
// the reserved-word-escaped `Resp.Body_K`.
func TestHTTPClientLowering(t *testing.T) {
	t.Parallel()
	str := func(v string) *ir.Lit {
		return &ir.Lit{Kind: ir.LitString, Value: "\"" + v + "\""}
	}
	respT := &ir.PointerType{Elem: &ir.NamedType{Name: "Response"}}
	out := emitMain(t, []string{"net/http", "fmt"},
		&ir.Assign{
			LHS:    []ir.Expr{idn("resp"), idn("err")},
			Define: true,
			RHS: []ir.Expr{&ir.Call{
				Fun:  &ir.Selector{X: idn("http"), Sel: "Get"},
				Args: []ir.Expr{str("http://x/")},
				ResultTypes: []ir.Type{
					respT, &ir.ErrorType{},
				},
			}},
		},
		&ir.Assign{
			LHS:    []ir.Expr{idn("c")},
			Define: true,
			RHS:    []ir.Expr{&ir.ZeroVal{Type: &ir.NamedType{Name: "Client"}}},
		},
		&ir.Assign{
			LHS:    []ir.Expr{idn("body")},
			Define: true,
			RHS:    []ir.Expr{&ir.MakeSlice{Elem: &ir.ByteType{}, Len: litInt("2")}},
		},
		&ir.Assign{
			LHS:    []ir.Expr{idn("resp2"), idn("err2")},
			Define: true,
			RHS: []ir.Expr{&ir.Call{
				Fun: &ir.Selector{X: idn("c"), Sel: "Post"},
				Args: []ir.Expr{
					str("http://x/"), str("text/plain"), idn("body"),
				},
				ResultTypes: []ir.Type{
					respT, &ir.ErrorType{},
				},
			}},
		},
		&ir.Assign{
			LHS: []ir.Expr{idn("n")},
			RHS: []ir.Expr{&ir.Selector{X: idn("resp"), Sel: "StatusCode"}},
		},
		&ir.ExprStmt{X: &ir.Call{
			Fun: &ir.Selector{X: idn("fmt"), Sel: "Println"},
			Args: []ir.Expr{&ir.BuiltinCall{
				Name: "string",
				Args: []ir.Expr{&ir.Selector{X: idn("resp"), Sel: "Body"}},
			}},
		}},
	)
	for _, want := range []string{
		"Resp : Gada.Std.Http.Response_Access;",
		"Gada.Std.Http.Get (\"http://x/\", Resp, Err);",
		"C : Gada.Std.Http.Client;",
		"C.Post (\"http://x/\", \"text/plain\", Body_K, Resp2, Err2);",
		"N := Resp.StatusCode;",
		"Gada.Std.Bytes.To_String (Resp.Body_K)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

// TestIOReadAllOverHTTPBody pins the Phase 7 `io.ReadAll(r.Body)`
// lowering: the http port's Request/Response Body_K component is
// already the whole body as a Byte_Slice, so the 2-LHS out-call
// lowers to a direct assign plus a nil error rather than a call into
// Gada.Std.IO.Read_All (whose Reader_Access signature does not apply).
func TestIOReadAllOverHTTPBody(t *testing.T) {
	t.Parallel()
	out := emitMain(t, []string{"io", "net/http"},
		&ir.Assign{
			LHS:    []ir.Expr{idn("r")},
			Define: true,
			RHS: []ir.Expr{&ir.ZeroVal{
				Type: &ir.PointerType{Elem: &ir.NamedType{Name: "Request"}},
			}},
		},
		&ir.Assign{
			LHS:    []ir.Expr{idn("body"), idn("rerr")},
			Define: true,
			RHS: []ir.Expr{&ir.Call{
				Fun:  &ir.Selector{X: idn("io"), Sel: "ReadAll"},
				Args: []ir.Expr{&ir.Selector{X: idn("r"), Sel: "Body"}},
				ResultTypes: []ir.Type{
					&ir.SliceType{Elem: &ir.ByteType{}}, &ir.ErrorType{},
				},
			}},
		},
	)
	for _, want := range []string{
		"Body_K := R.Body_K;",
		"Rerr := Gada.Std.Errors.No_Error;",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Read_All") {
		t.Errorf("Read_All must not appear for a Body selector arg:\n%s", out)
	}
}

// TestHTTPHandleFuncForcesMainTypesLayout pins the Phase 7 layout
// rule: a package main file containing `http.HandleFunc(p, fn)` must
// emit the three-unit Main_Types layout, because `fn'Access` is only
// legal for a library-level subprogram (Handler_Func is a
// library-level access type) — nesting fn inside procedure Main would
// be a non-local-pointer error. A file that imports net/http but only
// calls ListenAndServe keeps the single-unit layout.
func TestHTTPHandleFuncForcesMainTypesLayout(t *testing.T) {
	t.Parallel()
	str := &ir.Lit{Kind: ir.LitString, Value: `"/echo"`}
	handleFunc := &ir.ExprStmt{X: &ir.Call{
		Fun:  &ir.Selector{X: idn("http"), Sel: "HandleFunc"},
		Args: []ir.Expr{str, idn("echo")},
	}}
	listenOnly := &ir.Assign{
		LHS:    []ir.Expr{idn("err")},
		Define: true,
		RHS: []ir.Expr{&ir.Call{
			Fun:  &ir.Selector{X: idn("http"), Sel: "ListenAndServe"},
			Args: []ir.Expr{&ir.Lit{Kind: ir.LitString, Value: `"127.0.0.1:0"`}},
			ResultTypes: []ir.Type{
				&ir.ErrorType{},
			},
		}},
	}
	mk := func(stmt ir.Stmt) *ir.Package {
		return &ir.Package{Name: "main", Files: []*ir.File{
			{Name: "x.go", Imports: []string{"net/http"}, Decls: []ir.Decl{
				&ir.Function{Name: "echo"},
				funcMain(stmt),
			}},
		}}
	}
	files, err := PackageFiles(mk(handleFunc))
	if err != nil {
		t.Fatalf("emit: %v", err)
	}
	if _, ok := files["main_types.ads"]; !ok {
		t.Errorf("HandleFunc file missing main_types.ads; got %v", fileKeys(files))
	}
	if _, ok := files["main_types.adb"]; !ok {
		t.Errorf("HandleFunc file missing main_types.adb; got %v", fileKeys(files))
	}
	if !strings.Contains(files["main.adb"],
		"Gada.Std.Http.Handle_Func (\"/echo\", Echo'Access);") {
		t.Errorf("main.adb missing Handle_Func 'Access call:\n%s",
			files["main.adb"])
	}
	if !strings.Contains(files["main_types.adb"], "procedure Echo") {
		t.Errorf("main_types.adb missing library-level Echo:\n%s",
			files["main_types.adb"])
	}
	files, err = PackageFiles(mk(listenOnly))
	if err != nil {
		t.Fatalf("emit: %v", err)
	}
	if _, ok := files["main_types.ads"]; ok {
		t.Errorf("ListenAndServe-only file must keep single-unit layout; got %v",
			fileKeys(files))
	}
}

func fileKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// TestHTTPServerExitMain verifies ADR-0011 behavior for HTTP servers:
// a package main that spawns goroutines and calls http.ListenAndServe
// must NOT emit Gada.Std.Http.Stop_Server or Gada.Async.Scheduler.Shutdown.
// Instead, it emits Gada.Core.Process.Exit_Main which ends the process
// immediately without joining goroutines (Go semantics).
func TestHTTPServerExitMain(t *testing.T) {
	t.Parallel()
	// package must be named "main" for the scheduler wrap to emit
	pkg := &ir.Package{Name: "main", Files: []*ir.File{
		{Name: "x.go", Imports: []string{"net/http"}, Decls: []ir.Decl{
			&ir.Function{Name: "f"},
			funcMain(
				&ir.Assign{
					LHS:    []ir.Expr{idn("err")},
					Define: true,
					RHS: []ir.Expr{&ir.Call{
						Fun:  &ir.Selector{X: idn("http"), Sel: "ListenAndServe"},
						Args: []ir.Expr{&ir.Lit{Kind: ir.LitString, Value: `"127.0.0.1:0"`}},
						ResultTypes: []ir.Type{
							&ir.ErrorType{},
						},
					}},
				},
				&ir.GoStmt{Call: &ir.Call{Fun: idn("f")}},
			),
		}},
	}}
	files, err := PackageFiles(pkg)
	if err != nil {
		t.Fatalf("emit: %v", err)
	}
	out := flattenSpaces(files["main.adb"])
	// Per ADR-0011, should NOT emit Stop_Server or Shutdown
	if strings.Contains(out, "Gada.Std.Http.Stop_Server;") {
		t.Fatalf("should NOT emit Stop_Server per ADR-0011, got:\n%s", out)
	}
	if strings.Contains(out, "Gada.Async.Scheduler.Shutdown;") {
		t.Fatalf("should NOT emit Shutdown per ADR-0011, got:\n%s", out)
	}
	// Should emit Exit_Main
	if !strings.Contains(out, "Gada.Core.Process.Exit_Main;") {
		t.Fatalf("missing Exit_Main in:\n%s", out)
	}
}

// TestMainTypesLayoutJSONMarshalersBeforeBodies pins the ordering fix:
// in the three-unit Main_Types layout, the generated Json_Marshal_T
// subprograms must be emitted BEFORE the handler bodies that call them
// (Ada has no forward references inside a declarative part), otherwise
// main_types.adb does not compile ("Json_Marshal_Msg is undefined").
func TestMainTypesLayoutJSONMarshalersBeforeBodies(t *testing.T) {
	t.Parallel()
	msg := &ir.TypeDecl{Name: "Msg", Underlying: &ir.StructType{Fields: []*ir.StructField{
		{Name: "N", Type: &ir.IntType{}},
	}}}
	echo := &ir.Function{Name: "echo", Body: []ir.Stmt{
		&ir.Assign{LHS: []ir.Expr{idn("m")}, Define: true,
			RHS: []ir.Expr{&ir.ZeroVal{Type: &ir.NamedType{Name: "Msg"}}}},
		&ir.Assign{LHS: []ir.Expr{idn("b"), idn("err")}, Define: true,
			RHS: []ir.Expr{&ir.Call{
				Fun:  &ir.Selector{X: idn("json"), Sel: "Marshal"},
				Args: []ir.Expr{idn("m")},
				ResultTypes: []ir.Type{
					&ir.SliceType{Elem: &ir.ByteType{}}, &ir.ErrorType{},
				},
			}}},
	}}
	pkg := &ir.Package{Name: "main", Files: []*ir.File{
		{Name: "x.go", Imports: []string{"net/http", "encoding/json"}, Decls: []ir.Decl{
			msg,
			echo,
			funcMain(&ir.ExprStmt{X: &ir.Call{
				Fun:  &ir.Selector{X: idn("http"), Sel: "HandleFunc"},
				Args: []ir.Expr{&ir.Lit{Kind: ir.LitString, Value: `"/echo"`}, idn("echo")},
			}}),
		}},
	}}
	files, err := PackageFiles(pkg)
	if err != nil {
		t.Fatalf("emit: %v", err)
	}
	body, ok := files["main_types.adb"]
	if !ok {
		t.Fatalf("missing main_types.adb; got %v", fileKeys(files))
	}
	mi := strings.Index(body, "Json_Marshal_Msg")
	ei := strings.Index(body, "procedure Echo")
	if mi < 0 || ei < 0 {
		t.Fatalf("marshaler or Echo body missing in main_types.adb:\n%s", body)
	}
	if mi > ei {
		t.Errorf("Json_Marshal_Msg (offset %d) emitted after the Echo body (offset %d); "+
			"Ada needs it before — no forward references in a declarative part:\n%s", mi, ei, body)
	}
}

// emitMainPkg is emitMain for a `package main` file: main becomes the
// Ada main procedure, so the program-exit lowering applies.
func emitMainPkg(t *testing.T, imports []string, body ...ir.Stmt) string {
	t.Helper()
	pkg := &ir.Package{Name: "main", Files: []*ir.File{
		{Name: "x.go", Imports: imports, Decls: []ir.Decl{funcMain(body...)}},
	}}
	var buf bytes.Buffer
	if err := Package(pkg, &buf); err != nil {
		t.Fatalf("emit: %v", err)
	}
	checkHiddenNames(t, "x.adb", buf.String())
	return flattenSpaces(buf.String())
}

// TestTimeOnlyMainExitsEmit pins Go main-return semantics for a main
// with no `go` statement that uses time (regression: Stop_All was only
// emitted under needsAsyncScheduler, so `<-time.Tick(d)` programs never
// exited; ADR-0011). Main ends through Gada.Core.Process.Exit_Main and
// an escaping exception through Unhandled — nothing joins or stops
// timers.
func TestTimeOnlyMainExitsEmit(t *testing.T) {
	t.Parallel()
	out := emitMainPkg(t, []string{"time"},
		&ir.Assign{
			LHS:    []ir.Expr{idn("tick")},
			Define: true,
			RHS: []ir.Expr{&ir.Call{
				Fun: &ir.Selector{X: idn("time"), Sel: "Tick"},
				Args: []ir.Expr{&ir.BinOp{
					Op: "*",
					X:  litInt("100"),
					Y:  &ir.Selector{X: idn("time"), Sel: "Millisecond"},
				}},
				ResultTypes: []ir.Type{
					&ir.ChanType{Elem: &ir.NamedType{Name: "Time"}},
				},
			}},
		},
	)
	for _, want := range []string{
		"with Gada.Core.Process;",
		"Gada.Core.Process.Exit_Main; exception when E : others => Gada.Core.Process.Unhandled (E); end Main;",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	for _, bad := range []string{"Stop_All", "Scheduler.Shutdown", "Scheduler.Init"} {
		if strings.Contains(out, bad) {
			t.Errorf("unexpected %q in:\n%s", bad, out)
		}
	}
}

// TestProcessExitRunsMainDefersFirst pins that a main which exits via
// Exit_Main declares its Defer_Blocks in the inner block (so they run
// before the process ends) rather than in Main's declarative part,
// whose finalization Exit_Main would skip.
func TestProcessExitRunsMainDefersFirst(t *testing.T) {
	t.Parallel()
	out := emitMainPkg(t, []string{"time"},
		&ir.DeferStmt{Call: &ir.Call{Fun: idn("cleanup")}},
		&ir.Call{
			Fun:  &ir.Selector{X: idn("time"), Sel: "Sleep"},
			Args: []ir.Expr{litInt("1")},
		},
	)
	begin := strings.Index(out, "begin")
	decl := strings.Index(out, "Defer_Block")
	exit := strings.Index(out, "Gada.Core.Process.Exit_Main;")
	inner := strings.LastIndex(out, "end; Gada.Core.Process.Exit_Main;")
	if begin < 0 || decl < begin || exit < decl || inner < 0 {
		t.Errorf("defers must be declared after Main's begin and close before Exit_Main:\n%s", out)
	}
}

// TestPlainMainHasNoProcessExit pins that a task-free program keeps
// the plain return (nothing to abandon), while an exception escaping
// it still goes through Gada.Core.Process.Unhandled (exit status 2).
func TestPlainMainHasNoProcessExit(t *testing.T) {
	t.Parallel()
	out := emitMainPkg(t, []string{"strings"},
		&ir.Call{
			Fun:  &ir.Selector{X: idn("strings"), Sel: "ToUpper"},
			Args: []ir.Expr{&ir.Lit{Kind: ir.LitString, Value: `"x"`}},
		},
	)
	if strings.Contains(out, "Exit_Main") {
		t.Errorf("unexpected process exit in a task-free main:\n%s", out)
	}
	// An escaping exception still exits 2 with Go's report (not GNAT's
	// last-chance status 1), so even a task-free main has the handler.
	if !strings.Contains(out, "when E : others => Gada.Core.Process.Unhandled (E);") {
		t.Errorf("task-free main lacks the panic exit handler:\n%s", out)
	}
}

// syncCallOut emits a main whose local `v` has the sync type typ and
// whose body is the given method calls on v (plus an optional helper
// function `hello` for Once.Do).
func syncCallOut(t *testing.T, typ string, calls ...ir.Stmt) (string, error) {
	t.Helper()
	body := append([]ir.Stmt{&ir.Assign{
		LHS:    []ir.Expr{idn("v")},
		Define: true,
		RHS:    []ir.Expr{&ir.ZeroVal{Type: &ir.NamedType{Name: typ}}},
	}}, calls...)
	hello := &ir.Function{Name: "hello", Body: []ir.Stmt{&ir.Return{}}}
	withArg := &ir.Function{Name: "takesArg",
		Params: []*ir.Param{{Name: "n", Type: &ir.IntType{}}},
		Body:   []ir.Stmt{&ir.Return{}}}
	pkg := &ir.Package{Name: "main", Files: []*ir.File{
		{Name: "x.go", Imports: []string{"sync"},
			Decls: []ir.Decl{hello, withArg, funcMain(body...)}},
	}}
	var buf bytes.Buffer
	err := Package(pkg, &buf)
	return flattenSpaces(buf.String()), err
}

func vcall(sel string, args ...ir.Expr) ir.Stmt {
	return &ir.Call{Fun: &ir.Selector{X: idn("v"), Sel: sel}, Args: args}
}

// TestSyncMethodNamesEmit pins one lowering per sync method
// (regression: members went through adaIdent, so RLock/RUnlock/TryLock
// emitted names the runtime does not declare, Cond's package-level
// procedures were dot-called, and once.Do passed a bare name where an
// access value is required).
func TestSyncMethodNamesEmit(t *testing.T) {
	t.Parallel()
	cases := []struct {
		typ  string
		call ir.Stmt
		want string
	}{
		{"Mutex", vcall("Lock"), "V.Lock;"},
		{"Mutex", vcall("Unlock"), "V.Unlock;"},
		{"Mutex", vcall("TryLock"), "if V.Try_Lock then null; end if;"},
		{"RWMutex", vcall("Lock"), "V.Lock;"},
		{"RWMutex", vcall("Unlock"), "V.Unlock;"},
		{"RWMutex", vcall("RLock"), "V.R_Lock;"},
		{"RWMutex", vcall("RUnlock"), "V.R_Unlock;"},
		{"RWMutex", vcall("TryLock"), "if V.Try_Lock then null; end if;"},
		{"RWMutex", vcall("TryRLock"), "if V.Try_R_Lock then null; end if;"},
		{"WaitGroup", vcall("Add", litInt("2")), "V.Add (2);"},
		{"WaitGroup", vcall("Done"), "V.Done;"},
		{"WaitGroup", vcall("Wait"), "V.Wait;"},
		{"Once", vcall("Do", idn("hello")), "V.Do_K (Hello'Access);"},
		{"Cond", vcall("Wait"), "Gada.Std.Sync.Wait (V);"},
		{"Cond", vcall("Signal"), "Gada.Std.Sync.Signal (V);"},
		{"Cond", vcall("Broadcast"), "Gada.Std.Sync.Broadcast (V);"},
	}
	for _, tc := range cases {
		out, err := syncCallOut(t, tc.typ, tc.call)
		if err != nil {
			t.Errorf("%s: emit: %v", tc.want, err)
			continue
		}
		if !strings.Contains(out, tc.want) {
			t.Errorf("%s.%s: missing %q in:\n%s", tc.typ,
				tc.call.(*ir.Call).Fun.(*ir.Selector).Sel, tc.want, out)
		}
	}
}

// TestSyncOnceDoRejectsNonFunction pins the loud failure for once.Do
// arguments that have no access-to-procedure lowering.
func TestSyncOnceDoRejectsNonFunction(t *testing.T) {
	t.Parallel()
	for _, arg := range []ir.Expr{idn("takesArg"), idn("notAFunc"), litInt("1")} {
		if _, err := syncCallOut(t, "Once", vcall("Do", arg)); err == nil ||
			!strings.Contains(err.Error(), "sync.Once.Do") {
			t.Errorf("once.Do(%T) err = %v, want a sync.Once.Do error", arg, err)
		}
	}
}

// TestDeadlockDetectionOptIn pins that a `package main` whose main
// task can block on a channel arms Go's deadlock report
// (Scheduler.Set_Deadlock_Detection) and withs the scheduler, while a
// non-main package (hand-written-Ada callers) and a channel-free main
// never opt in (PR #46 review finding #11).
func TestDeadlockDetectionOptIn(t *testing.T) {
	t.Parallel()
	mk := &ir.Assign{
		LHS:    []ir.Expr{idn("c")},
		Define: true,
		RHS:    []ir.Expr{&ir.MakeChan{Elem: &ir.IntType{}, Capacity: litInt("1")}},
	}
	const on = "Gada.Async.Scheduler.Set_Deadlock_Detection (True);"
	out := emitMainPkg(t, nil, mk)
	for _, want := range []string{"with Gada.Async.Scheduler;", on} {
		if !strings.Contains(out, want) {
			t.Errorf("chan main: missing %q in:\n%s", want, out)
		}
	}
	if out := emitMainPkg(t, []string{"sync"}); !strings.Contains(out, on) {
		t.Errorf("sync main (Cond can block): missing %q in:\n%s", on, out)
	}
	if out := emitMain(t, nil, mk); strings.Contains(out, "Set_Deadlock_Detection") {
		t.Errorf("non-main package must not opt in:\n%s", out)
	}
	if out := emitMainPkg(t, []string{"strings"}); strings.Contains(out, "Set_Deadlock_Detection") {
		t.Errorf("channel-free main must not opt in:\n%s", out)
	}
}

// TestAliasedStdlibImport is the regression test for PR #45 review #13:
// `import str "strings"; str.ToUpper(s)` must lower through the alias
// (the emitter used to key stdlib imports by path segment only, so the
// call fell through to the method-call path).
func TestAliasedStdlibImport(t *testing.T) {
	t.Parallel()
	pkg := &ir.Package{Name: "p", Files: []*ir.File{{
		Name:    "x.go",
		Imports: []string{"strings"},
		Aliases: map[string]string{"strings": "str"},
		Decls: []ir.Decl{funcMain(
			&ir.Assign{
				LHS:    []ir.Expr{idn("u")},
				Define: true,
				RHS: []ir.Expr{&ir.Call{
					Fun:         &ir.Selector{X: idn("str"), Sel: "ToUpper"},
					Args:        []ir.Expr{&ir.Lit{Kind: ir.LitString, Value: `"go"`}},
					ResultTypes: []ir.Type{&ir.StringType{}},
				}},
			},
			&ir.Call{
				Fun:  &ir.Selector{X: idn("str"), Sel: "Contains"},
				Args: []ir.Expr{idn("u"), &ir.Lit{Kind: ir.LitString, Value: `"G"`}},
			},
		)},
	}}}
	var buf bytes.Buffer
	if err := Package(pkg, &buf); err != nil {
		t.Fatalf("emit: %v", err)
	}
	out := flattenSpaces(buf.String())
	for _, want := range []string{
		"with Gada.Std.Strings;",
		`Gada.Std.Strings.To_Upper ("go")`,
		`Gada.Std.Strings.Contains (`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Str.") {
		t.Errorf("alias leaked into the Ada output:\n%s", out)
	}
}

// TestUnsupportedImportForms pins the loud rejections that keep aliased
// imports from silently miscompiling: a renamed fmt (whose Println
// special case matches the literal `fmt` prefix) and dot imports.
func TestUnsupportedImportForms(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		imp, alias, want string
	}{
		{"fmt", "f", `renamed import of "fmt"`},
		{"strings", ".", "dot import"},
	} {
		pkg := &ir.Package{Name: "p", Files: []*ir.File{{
			Name: "x.go", Imports: []string{c.imp},
			Aliases: map[string]string{c.imp: c.alias},
			Decls:   []ir.Decl{funcMain()},
		}}}
		var buf bytes.Buffer
		err := Package(pkg, &buf)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("import %s %q: err = %v, want %q", c.alias, c.imp, err, c.want)
		}
	}
}

// TestErrorWithClauseFromBoundErrors is the regression test for PR #45
// review #3: a strconv-only program binding `n, err := strconv.Atoi(s)`
// names Gada.Std.Errors.Error_Access, so it needs the with/use type
// clause even though neither os nor errors is imported. The same holds
// for an `error` in a function signature.
func TestErrorWithClauseFromBoundErrors(t *testing.T) {
	t.Parallel()
	const with = "with Gada.Std.Errors; use type Gada.Std.Errors.Error_Access;"
	out := emitMain(t, []string{"strconv"},
		&ir.Assign{
			LHS:    []ir.Expr{idn("n"), idn("err")},
			Define: true,
			RHS: []ir.Expr{&ir.Call{
				Fun:         &ir.Selector{X: idn("strconv"), Sel: "Atoi"},
				Args:        []ir.Expr{&ir.Lit{Kind: ir.LitString, Value: `"12"`}},
				ResultTypes: []ir.Type{&ir.IntType{}, &ir.ErrorType{}},
			}},
		},
		&ir.If{
			Cond: &ir.BinOp{Op: "!=", X: idn("err"), Y: &ir.Lit{Kind: ir.LitNil}},
			Then: []ir.Stmt{&ir.Return{}},
		},
	)
	if !strings.Contains(out, with) {
		t.Errorf("strconv-only Atoi: missing %q in:\n%s", with, out)
	}
	if !strings.Contains(out, `Gada.Std.Strconv.Atoi ("12", N, Err);`) {
		t.Errorf("missing the out-call in:\n%s", out)
	}

	// No imports at all: `func check() error` alone needs the clause.
	pkg := &ir.Package{Name: "p", Files: []*ir.File{{
		Name: "x.go",
		Decls: []ir.Decl{&ir.Function{
			Name:    "check",
			Results: []*ir.Param{{Type: &ir.ErrorType{}}},
			Body:    []ir.Stmt{&ir.Return{Results: []ir.Expr{&ir.Lit{Kind: ir.LitNil}}}},
		}},
	}}}
	var buf bytes.Buffer
	if err := Package(pkg, &buf); err != nil {
		t.Fatalf("emit: %v", err)
	}
	if !strings.Contains(flattenSpaces(buf.String()), with) {
		t.Errorf("error result: missing %q in:\n%s", with, buf.String())
	}
}

// TestBlankOutCallLHS is the regression test for PR #45 review #10:
// `n, _ := strconv.Atoi(s)` / `_, err := os.ReadFile(p)` emitted `_`
// as an Ada identifier ("identifier cannot start with underline"). Each
// blank gets its own Discard_N local in its out position.
func TestBlankOutCallLHS(t *testing.T) {
	t.Parallel()
	atoi := func(lhs ...ir.Expr) *ir.Assign {
		return &ir.Assign{
			LHS:    lhs,
			Define: true,
			RHS: []ir.Expr{&ir.Call{
				Fun:         &ir.Selector{X: idn("strconv"), Sel: "Atoi"},
				Args:        []ir.Expr{&ir.Lit{Kind: ir.LitString, Value: `"7"`}},
				ResultTypes: []ir.Type{&ir.IntType{}, &ir.ErrorType{}},
			}},
		}
	}
	out := emitMain(t, []string{"strconv"},
		atoi(idn("n"), idn("_")),
		atoi(idn("_"), idn("err")),
		&ir.Assign{
			LHS:    []ir.Expr{idn("_"), idn("q")},
			Define: true,
			RHS: []ir.Expr{&ir.Call{
				Fun:         &ir.Selector{X: idn("strconv"), Sel: "Unquote"},
				Args:        []ir.Expr{&ir.Lit{Kind: ir.LitString, Value: `"x"`}},
				ResultTypes: []ir.Type{&ir.StringType{}, &ir.ErrorType{}},
			}},
		},
	)
	for _, want := range []string{
		"Gada_Discard_1 : Gada.Std.Errors.Error_Access;",
		`Gada.Std.Strconv.Atoi ("7", N, Gada_Discard_1);`,
		"Gada_Discard_2 : Gada.Core.Ints.Int;",
		`Gada.Std.Strconv.Atoi ("7", Gada_Discard_2, Err);`,
		`Gada_Discard_3 : Ada.Strings.Unbounded.Unbounded_String := Ada.Strings.Unbounded.To_Unbounded_String ("");`,
		`Gada.Std.Strconv.Unquote ("x", Gada_Discard_3, Q);`,
		"with Ada.Strings.Unbounded;",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, " _ ") || strings.Contains(out, ", _") {
		t.Errorf("blank identifier leaked into Ada:\n%s", out)
	}
}

// TestFloatBitSizeDropped is the regression test for PR #45 review #4:
// `f, err := strconv.ParseFloat(s, 64)` emitted `Parse_Float ("1.5",
// 64, F, Err)`, but the Ada port has no bitSize parameter ("too many
// arguments"). bitSize 64 is dropped for ParseFloat and FormatFloat;
// 32 (float32) and a non-constant bitSize are rejected loudly.
func TestFloatBitSizeDropped(t *testing.T) {
	t.Parallel()
	parse := func(bits ir.Expr) *ir.Assign {
		return &ir.Assign{
			LHS:    []ir.Expr{idn("f"), idn("err")},
			Define: true,
			RHS: []ir.Expr{&ir.Call{
				Fun:         &ir.Selector{X: idn("strconv"), Sel: "ParseFloat"},
				Args:        []ir.Expr{&ir.Lit{Kind: ir.LitString, Value: `"1.5"`}, bits},
				ResultTypes: []ir.Type{&ir.Float64Type{}, &ir.ErrorType{}},
			}},
		}
	}
	out := emitMain(t, []string{"strconv"},
		parse(litInt("64")),
		&ir.Assign{
			LHS:    []ir.Expr{idn("s")},
			Define: true,
			RHS: []ir.Expr{&ir.Call{
				Fun:         &ir.Selector{X: idn("strconv"), Sel: "FormatFloat"},
				Args:        []ir.Expr{idn("f"), idn("verb"), litInt("-1"), litInt("64")},
				ResultTypes: []ir.Type{&ir.StringType{}},
			}},
		},
	)
	for _, want := range []string{
		`Gada.Std.Strconv.Parse_Float ("1.5", F, Err);`,
		`Gada.Std.Strconv.Format_Float (F, Verb, (-1))`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	for _, c := range []struct {
		bits ir.Expr
		want string
	}{
		{litInt("32"), "bitSize 32"},
		{idn("n"), "bitSize must be the constant 64"},
	} {
		pkg := &ir.Package{Name: "p", Files: []*ir.File{{
			Name: "x.go", Imports: []string{"strconv"},
			Decls: []ir.Decl{funcMain(parse(c.bits))},
		}}}
		var buf bytes.Buffer
		if err := Package(pkg, &buf); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("bitSize %v: err = %v, want %q", c.bits, err, c.want)
		}
	}
}

// TestMainEarlyReturnReachesExitMain is the regression test for the
// review-fix verification finding on ADR-0011: a `return` inside main
// lowered to Ada `return;`, skipping Gada.Core.Process.Exit_Main, so a
// main with a parked goroutine or live timer hung instead of exiting.
// The body is wrapped in the Go_Main_Body loop and the return lowers to
// `exit Go_Main_Body;`; defers (inner block) still run before the exit.
func TestMainEarlyReturnReachesExitMain(t *testing.T) {
	t.Parallel()
	cond := &ir.BinOp{Op: "==", X: litInt("1"), Y: litInt("1")}
	out := emitMainPkg(t, []string{"time"},
		&ir.DeferStmt{Call: &ir.Call{Fun: idn("cleanup")}},
		&ir.If{Cond: cond, Then: []ir.Stmt{&ir.Return{}}},
		&ir.Call{
			Fun:  &ir.Selector{X: idn("time"), Sel: "Sleep"},
			Args: []ir.Expr{litInt("1")},
		},
	)
	for _, want := range []string{
		"Go_Main_Body : loop",
		"then exit Go_Main_Body; end if;",
		"exit Go_Main_Body; end loop Go_Main_Body; exception when E : Storage_Error => Gada.Core.Process.Fatal (E); raise; end; Gada.Core.Process.Exit_Main;",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "return;") {
		t.Errorf("main's return must not lower to Ada return:\n%s", out)
	}
}

// TestMainReturnWithoutProcessExitStaysReturn pins that a main which
// owns no runtime tasks keeps the plain Ada `return;` (no wrapper loop).
func TestMainReturnWithoutProcessExitStaysReturn(t *testing.T) {
	t.Parallel()
	cond := &ir.BinOp{Op: "==", X: litInt("1"), Y: litInt("1")}
	out := emitMainPkg(t, []string{"strings"},
		&ir.If{Cond: cond, Then: []ir.Stmt{&ir.Return{}}},
	)
	if !strings.Contains(out, "then return; end if;") {
		t.Errorf("want plain return in:\n%s", out)
	}
	if strings.Contains(out, "Go_Main_Body") {
		t.Errorf("unexpected exit loop in:\n%s", out)
	}
}

// TestBodyHasReturn covers every control-flow arm bodyHasReturn walks.
func TestBodyHasReturn(t *testing.T) {
	t.Parallel()
	ret := []ir.Stmt{&ir.Return{}}
	cases := []struct {
		name string
		body []ir.Stmt
		want bool
	}{
		{"empty", nil, false},
		{"plain", ret, true},
		{"if-then", []ir.Stmt{&ir.If{Then: ret}}, true},
		{"if-else", []ir.Stmt{&ir.If{Else: ret}}, true},
		{"if-none", []ir.Stmt{&ir.If{Then: []ir.Stmt{&ir.ExprStmt{X: litInt("1")}}}}, false},
		{"for", []ir.Stmt{&ir.For{Body: ret}}, true},
		{"for-none", []ir.Stmt{&ir.For{}}, false},
		{"range", []ir.Stmt{&ir.RangeStmt{Body: ret}}, true},
		{"range-none", []ir.Stmt{&ir.RangeStmt{}}, false},
		{"select", []ir.Stmt{&ir.SelectStmt{Cases: []*ir.SelectCase{{}, {Body: ret}}}}, true},
		{"select-none", []ir.Stmt{&ir.SelectStmt{Cases: []*ir.SelectCase{{}}}}, false},
		{"typeswitch", []ir.Stmt{&ir.TypeSwitch{Cases: []*ir.TypeSwitchCase{{Body: ret}}}}, true},
		{"typeswitch-none", []ir.Stmt{&ir.TypeSwitch{Cases: []*ir.TypeSwitchCase{{}}}}, false},
	}
	for _, c := range cases {
		if got := bodyHasReturn(c.body); got != c.want {
			t.Errorf("%s: bodyHasReturn = %v, want %v", c.name, got, c.want)
		}
	}
}
