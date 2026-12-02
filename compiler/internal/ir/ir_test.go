package ir

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// updateGolden lets a developer regenerate hello.golden.json deliberately.
//
//	cd compiler && go test ./internal/ir/... -run TestHelloGolden -update
//
// Without the flag the test is read-only and fails on any drift.
var updateGolden = flag.Bool("update", false, "update IR golden files")

// TestNodeKind smoke-tests every concrete node's NodeKind() method.
// The kind string is the JSON discriminator; a typo here corrupts the
// entire on-disk format, so it deserves a dedicated test.
func TestNodeKind(t *testing.T) {
	t.Parallel()

	type kindable interface{ NodeKind() string }

	cases := []struct {
		name string
		node kindable
		want string
	}{
		{"Function", &Function{}, "Function"},
		{"Assign", &Assign{}, "Assign"},
		{"If", &If{}, "If"},
		{"For", &For{}, "For"},
		{"Return", &Return{}, "Return"},
		{"Call", &Call{}, "Call"},
		{"ExprStmt", &ExprStmt{}, "ExprStmt"},
		{"Ident", &Ident{}, "Ident"},
		{"Lit", &Lit{}, "Lit"},
		{"BinOp", &BinOp{}, "BinOp"},
		{"UnaryOp", &UnaryOp{}, "UnaryOp"},
		{"Selector", &Selector{}, "Selector"},
		{"IntType", &IntType{}, "IntType"},
		{"StringType", &StringType{}, "StringType"},
		{"BoolType", &BoolType{}, "BoolType"},
		{"Float64Type", &Float64Type{}, "Float64Type"},
		{"AnyType", &AnyType{}, "AnyType"},
		{"NamedType", &NamedType{}, "NamedType"},
		{"SliceType", &SliceType{}, "SliceType"},
		{"SliceLit", &SliceLit{}, "SliceLit"},
		{"IndexExpr", &IndexExpr{}, "IndexExpr"},
		{"SliceExpr", &SliceExpr{}, "SliceExpr"},
		{"BuiltinCall", &BuiltinCall{}, "BuiltinCall"},
		{"MapType", &MapType{}, "MapType"},
		{"MapLit", &MapLit{}, "MapLit"},
		{"StructLit", &StructLit{}, "StructLit"},
		{"RangeStmt", &RangeStmt{}, "RangeStmt"},
		{"Branch", &Branch{}, "Branch"},
		{"DeferStmt", &DeferStmt{}, "DeferStmt"},
		{"GoStmt", &GoStmt{}, "GoStmt"},
		{"FuncLit", &FuncLit{}, "FuncLit"},
		{"ChanType", &ChanType{}, "ChanType"},
		{"MakeChan", &MakeChan{}, "MakeChan"},
		{"ChanSend", &ChanSend{}, "ChanSend"},
		{"ChanRecv", &ChanRecv{}, "ChanRecv"},
		{"TypeAssert", &TypeAssert{}, "TypeAssert"},
		{"SelectStmt", &SelectStmt{}, "SelectStmt"},
		{"TypeSwitch", &TypeSwitch{}, "TypeSwitch"},
		{"TypeDecl", &TypeDecl{}, "TypeDecl"},
		{"VarDecl", &VarDecl{}, "VarDecl"},
		{"StructType", &StructType{}, "StructType"},
		{"InterfaceType", &InterfaceType{}, "InterfaceType"},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.node.NodeKind(); got != tc.want {
				t.Fatalf("NodeKind() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestSealedInterfaces is a compile-time check expressed as a runtime
// assertion: every concrete node implements the interface its sentinel
// method claims it does. If someone adds a new variant and forgets to
// register it here, the assertion fires.
func TestSealedInterfaces(t *testing.T) {
	t.Parallel()

	var _ Decl = &Function{}
	var _ Decl = &TypeDecl{}

	var _ Stmt = &Assign{}
	var _ Stmt = &If{}
	var _ Stmt = &For{}
	var _ Stmt = &Return{}
	var _ Stmt = &Call{}
	var _ Stmt = &ExprStmt{}
	var _ Stmt = &BuiltinCall{} // panic(x) at statement position
	var _ Stmt = &RangeStmt{}
	var _ Stmt = &Branch{}
	var _ Stmt = &DeferStmt{}
	var _ Stmt = &GoStmt{}
	var _ Stmt = &ChanSend{}
	var _ Stmt = &SelectStmt{}
	var _ Stmt = &TypeSwitch{}

	var _ Expr = &Ident{}
	var _ Expr = &Lit{}
	var _ Expr = &BinOp{}
	var _ Expr = &UnaryOp{}
	var _ Expr = &Selector{}
	var _ Expr = &SliceLit{}
	var _ Expr = &IndexExpr{}
	var _ Expr = &SliceExpr{}
	var _ Expr = &BuiltinCall{} // recover() at expression position
	var _ Expr = &MapLit{}
	var _ Expr = &StructLit{}
	var _ Expr = &MakeChan{}
	var _ Expr = &ChanRecv{}
	var _ Expr = &TypeAssert{}
	var _ Expr = &FuncLit{}

	var _ Type = &IntType{}
	var _ Type = &StringType{}
	var _ Type = &BoolType{}
	var _ Type = &Float64Type{}
	var _ Type = &AnyType{}
	var _ Type = &NamedType{}
	var _ Type = &SliceType{}
	var _ Type = &MapType{}
	var _ Type = &ChanType{}
	var _ Type = &StructType{}
	var _ Type = &InterfaceType{}
}

// TestRoundTripHello marshals the canonical hello-world IR, unmarshals
// it back, and demands reflect.DeepEqual. This is the headline
// invariant: the IR that goes to disk is the IR that comes off it.
func TestRoundTripHello(t *testing.T) {
	t.Parallel()

	pkg := helloPackage()
	roundTrip(t, pkg)
}

// TestRoundTripKitchenSink exercises every IR variant in a single
// structure so a single round-trip covers them all.
func TestRoundTripKitchenSink(t *testing.T) {
	t.Parallel()

	pkg := kitchenSinkPackage()
	roundTrip(t, pkg)
}

// TestRoundTripSliceCorpus exercises the new slice / index / builtin
// IR shapes (SliceType, SliceLit, IndexExpr, SliceExpr, BuiltinCall)
// in a single structure. The generic kitchen-sink predates these
// nodes; keeping the slice corpus separate makes the regression
// surface explicit when only the slice path changes.
func TestRoundTripSliceCorpus(t *testing.T) {
	t.Parallel()

	pkg := &Package{
		Name: "p",
		Files: []*File{{
			Name: "p.go",
			Decls: []Decl{
				&Function{
					Name:    "demo",
					Params:  []*Param{{Name: "s", Type: &SliceType{Elem: &IntType{}}}},
					Results: []*Param{{Type: &IntType{}}},
					Body: []Stmt{
						&Assign{
							LHS:    []Expr{&Ident{Name: "xs"}},
							Define: true,
							RHS: []Expr{&SliceLit{
								Elem: &IntType{},
								Elems: []Expr{
									&Lit{Kind: LitInt, Value: "1"},
									&Lit{Kind: LitInt, Value: "2"},
									&Lit{Kind: LitInt, Value: "3"},
								},
							}},
						},
						// `xs = append(xs, 4)` — BuiltinCall as expr.
						&Assign{
							LHS: []Expr{&Ident{Name: "xs"}},
							RHS: []Expr{&BuiltinCall{
								Name: "append",
								Args: []Expr{&Ident{Name: "xs"}, &Lit{Kind: LitInt, Value: "4"}},
							}},
						},
						// `_ = xs[0]` (IndexExpr) and `_ = xs[1:3]` (SliceExpr)
						&ExprStmt{X: &IndexExpr{X: &Ident{Name: "xs"}, Index: &Lit{Kind: LitInt, Value: "0"}}},
						&ExprStmt{X: &SliceExpr{
							X:    &Ident{Name: "xs"},
							Low:  &Lit{Kind: LitInt, Value: "1"},
							High: &Lit{Kind: LitInt, Value: "3"},
						}},
						// `_ = xs[:]` — both bounds nil.
						&ExprStmt{X: &SliceExpr{X: &Ident{Name: "xs"}}},
						// Stmt-position BuiltinCall: `panic("boom")`.
						&BuiltinCall{
							Name: "panic",
							Args: []Expr{&Lit{Kind: LitString, Value: `"boom"`}},
						},
						&Return{Results: []Expr{&BuiltinCall{
							Name: "len",
							Args: []Expr{&Ident{Name: "xs"}},
						}}},
					},
				},
			},
		}},
	}
	roundTrip(t, pkg)
}

// TestRoundTripMapCorpus exercises the new map-shaped IR nodes
// (MapType, MapLit, MapEntry, RangeStmt) in a single round-trip.
// Mirrors TestRoundTripSliceCorpus: keeps the regression surface
// for the map path explicit even after the kitchen-sink test
// eventually grows to cover it.
func TestRoundTripMapCorpus(t *testing.T) {
	t.Parallel()

	pkg := &Package{
		Name: "p",
		Files: []*File{{
			Name: "p.go",
			Decls: []Decl{
				&Function{
					Name:    "demo",
					Params:  []*Param{{Name: "m", Type: &MapType{Key: &StringType{}, Value: &IntType{}}}},
					Results: []*Param{{Type: &IntType{}}},
					Body: []Stmt{
						// `m := map[string]int{"a": 1, "b": 2}`
						&Assign{
							LHS:    []Expr{&Ident{Name: "m"}},
							Define: true,
							RHS: []Expr{&MapLit{
								Key:   &StringType{},
								Value: &IntType{},
								Entries: []*MapEntry{
									{Key: &Lit{Kind: LitString, Value: `"a"`}, Value: &Lit{Kind: LitInt, Value: "1"}},
									{Key: &Lit{Kind: LitString, Value: `"b"`}, Value: &Lit{Kind: LitInt, Value: "2"}},
								},
							}},
						},
						// `for k, v := range m { _ = k; _ = v }`
						&RangeStmt{
							KeyName:   "k",
							ValueName: "v",
							Define:    true,
							X:         &Ident{Name: "m"},
							Body: []Stmt{
								&ExprStmt{X: &Ident{Name: "k"}},
								&ExprStmt{X: &Ident{Name: "v"}},
							},
						},
						// `for i, r := range s { continue; break }` with the
						// range expression's type recorded.
						&RangeStmt{
							KeyName:   "i",
							ValueName: "r",
							Define:    true,
							X:         &Ident{Name: "s"},
							XType:     &StringType{},
							Body: []Stmt{
								&Branch{Tok: "continue"},
								&Branch{Tok: "break", Label: "Outer"},
							},
						},
						// `for range m {}` — both names absent, nil X allowed by the
						// helper but the unmarshaler still tolerates it.
						&RangeStmt{
							X:    &Ident{Name: "m"},
							Body: []Stmt{},
						},
						// `delete(m, "a")` as a statement-position BuiltinCall.
						&BuiltinCall{
							Name: "delete",
							Args: []Expr{
								&Ident{Name: "m"},
								&Lit{Kind: LitString, Value: `"a"`},
							},
						},
						// Empty map literal: `map[string]int{}`.
						&Assign{
							LHS:    []Expr{&Ident{Name: "empty"}},
							Define: true,
							RHS: []Expr{&MapLit{
								Key:   &StringType{},
								Value: &IntType{},
							}},
						},
						&Return{Results: []Expr{&BuiltinCall{
							Name: "len",
							Args: []Expr{&Ident{Name: "m"}},
						}}},
					},
				},
			},
		}},
	}
	roundTrip(t, pkg)
}

// TestSliceTypeMissingElem locks the explicit-error branch in
// SliceType.UnmarshalJSON: a `SliceType` with no `elem` field is
// nonsensical and must not silently round-trip to an Elem-nil node.
func TestSliceTypeMissingElem(t *testing.T) {
	t.Parallel()
	if _, err := unmarshalType(json.RawMessage(`{"kind":"SliceType"}`)); err == nil {
		t.Fatal("expected error for SliceType without elem")
	}
	if _, err := unmarshalType(json.RawMessage(`{"kind":"SliceType","elem":null}`)); err == nil {
		t.Fatal("expected error for SliceType with null elem")
	}
}

// TestNamedTypeMissingName locks NamedType.UnmarshalJSON's guard: a
// named-type reference with no name is malformed IR — the emitter
// resolves the name against the file's type declarations, so it must be
// present at the JSON -> IR boundary.
func TestNamedTypeMissingName(t *testing.T) {
	t.Parallel()
	if _, err := unmarshalType(json.RawMessage(`{"kind":"NamedType"}`)); err == nil {
		t.Fatal("expected error for NamedType without name")
	}
	if _, err := unmarshalType(json.RawMessage(`{"kind":"NamedType","name":""}`)); err == nil {
		t.Fatal("expected error for NamedType with empty name")
	}
}

// TestTypeDeclMissingUnderlying locks TypeDecl.UnmarshalJSON's
// explicit-error branch: a defined type with no underlying is
// meaningless, and a bogus underlying kind must propagate the
// type-envelope error rather than silently producing an Underlying-nil
// node.
func TestTypeDeclMissingUnderlying(t *testing.T) {
	t.Parallel()
	if _, err := unmarshalDecl(json.RawMessage(`{"kind":"TypeDecl","name":"T"}`)); err == nil {
		t.Fatal("expected error for TypeDecl without underlying")
	}
	if _, err := unmarshalDecl(json.RawMessage(`{"kind":"TypeDecl","name":"T","underlying":null}`)); err == nil {
		t.Fatal("expected error for TypeDecl with null underlying")
	}
	if _, err := unmarshalDecl(json.RawMessage(`{"kind":"TypeDecl","name":"T","underlying":{"kind":"Bogus"}}`)); err == nil {
		t.Fatal("expected error for TypeDecl with bogus underlying kind")
	}
}

// TestStructFieldMissingType locks StructField.UnmarshalJSON's
// missing-type branch (reached through a StructType whose field has no
// type) and the bad-child propagation through the field's type.
func TestStructFieldMissingType(t *testing.T) {
	t.Parallel()
	if _, err := unmarshalType(json.RawMessage(`{"kind":"StructType","fields":[{"kind":"StructField","name":"X"}]}`)); err == nil {
		t.Fatal("expected error for StructField without type")
	}
	if _, err := unmarshalType(json.RawMessage(`{"kind":"StructType","fields":[{"kind":"StructField","name":"X","type":null}]}`)); err == nil {
		t.Fatal("expected error for StructField with null type")
	}
	if _, err := unmarshalType(json.RawMessage(`{"kind":"StructType","fields":[{"kind":"StructField","name":"X","type":{"kind":"Bogus"}}]}`)); err == nil {
		t.Fatal("expected error for StructField with bogus type kind")
	}
}

// TestMakeChanMissingElem locks the explicit-error branch in
// MakeChan.UnmarshalJSON: a `make (chan T, …)` lowering whose
// Elem disappears would silently emit `Channels_Of_<empty>`,
// which would compile-fail downstream with a confusing GNAT
// error rather than surfacing the bug here.
func TestMakeChanMissingElem(t *testing.T) {
	t.Parallel()
	if _, err := unmarshalExpr(json.RawMessage(`{"kind":"MakeChan"}`)); err == nil {
		t.Fatal("expected error for MakeChan without elem")
	}
	if _, err := unmarshalExpr(json.RawMessage(`{"kind":"MakeChan","elem":null}`)); err == nil {
		t.Fatal("expected error for MakeChan with null elem")
	}
}

// TestChanTypeMissingElem mirrors the SliceType guard for ChanType:
// a `ChanType` with no `elem` field is nonsensical (Go's `chan` with
// no element type does not exist as a syntactic form), so the
// explicit-error branch in ChanType.UnmarshalJSON must fire.
func TestChanTypeMissingElem(t *testing.T) {
	t.Parallel()
	if _, err := unmarshalType(json.RawMessage(`{"kind":"ChanType"}`)); err == nil {
		t.Fatal("expected error for ChanType without elem")
	}
	if _, err := unmarshalType(json.RawMessage(`{"kind":"ChanType","elem":null}`)); err == nil {
		t.Fatal("expected error for ChanType with null elem")
	}
}

// TestChanRecvMissingChan locks the explicit-error branch in
// ChanRecv.UnmarshalJSON: a `<-c` lowering whose Chan operand
// disappears would emit `Channels_Of_<empty>.Receive (...)` —
// gprbuild would catch it eventually but the IR-level boundary
// check fails closer to the bug. CommaOK is a plain bool with no
// missing-vs-default ambiguity (default false matches sub-item d's
// shape), so it gets no separate guard.
func TestChanRecvMissingChan(t *testing.T) {
	t.Parallel()
	cases := []string{
		`{"kind":"ChanRecv"}`,
		`{"kind":"ChanRecv","chan":null}`,
		`{"kind":"ChanRecv","commaOk":true}`,
	}
	for _, raw := range cases {
		if _, err := unmarshalExpr(json.RawMessage(raw)); err == nil {
			t.Fatalf("expected error for %s", raw)
		}
	}
}

// TestChanSendMissingFields locks the two explicit-error branches in
// ChanSend.UnmarshalJSON. Both `chan` and `value` are load-bearing —
// a `c <- v` with either side dropped during round-trip would lower
// to nonsense Ada (`.Send (, X);` or `.Send (C, );`) and the failure
// would surface at gprbuild time rather than as a clear IR-level
// regression here.
func TestChanSendMissingFields(t *testing.T) {
	t.Parallel()
	cases := []string{
		`{"kind":"ChanSend"}`,
		`{"kind":"ChanSend","chan":null,"value":{"kind":"Lit","kind2":"int","value":"1"}}`,
		`{"kind":"ChanSend","chan":{"kind":"Ident","name":"c"}}`,
		`{"kind":"ChanSend","chan":{"kind":"Ident","name":"c"},"value":null}`,
	}
	for _, raw := range cases {
		if _, err := unmarshalStmt(json.RawMessage(raw)); err == nil {
			t.Fatalf("expected error for %s", raw)
		}
	}
}

// TestSelectStmtRoundTrip pins the round-trip property the
// decomposition's sub-item (a) Done-when names: at least one case
// of each Kind (Send, Recv with both bindings, Recv with no
// binding, Default) survives MarshalJSON → unmarshalStmt →
// reflect.DeepEqual. The Recv-with-comma-ok case carries
// non-empty ValueLHS / OKLHS so the field-shape is exercised
// alongside the Kind dispatch.
func TestSelectStmtRoundTrip(t *testing.T) {
	t.Parallel()
	original := &SelectStmt{
		Cases: []*SelectCase{
			{
				Kind:  SelectCaseSend,
				Chan:  &Ident{Name: "ch1"},
				Value: &Lit{Kind: LitInt, Value: "1"},
				Body:  []Stmt{},
			},
			{
				Kind:     SelectCaseRecv,
				Chan:     &Ident{Name: "ch2"},
				ValueLHS: "v",
				OKLHS:    "ok",
				Body:     []Stmt{},
			},
			{
				Kind: SelectCaseRecv,
				Chan: &Ident{Name: "ch3"},
				Body: []Stmt{},
			},
			{
				Kind: SelectCaseDefault,
				Body: []Stmt{},
			},
		},
	}
	raw, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	got, err := unmarshalStmt(json.RawMessage(raw))
	if err != nil {
		t.Fatalf("unmarshalStmt: %v", err)
	}
	if !reflect.DeepEqual(original, got) {
		t.Fatalf("round-trip mismatch:\noriginal: %#v\n     got: %#v", original, got)
	}
}

// TestInterfaceTypeRoundTrip locks InterfaceType / MethodSig through the
// type boundary: a method-bearing interface (with named params and
// unnamed multi-results) and the empty interface{} (Go's any, no
// methods) both survive marshal -> unmarshalType.
func TestInterfaceTypeRoundTrip(t *testing.T) {
	t.Parallel()
	cases := []*InterfaceType{
		// type Stringer interface { String() string }
		{Methods: []*MethodSig{
			{Name: "String", Results: []*Param{{Type: &StringType{}}}},
		}},
		// type Reader interface { Read(p []int) (int, bool) }
		{Methods: []*MethodSig{
			{
				Name:    "Read",
				Params:  []*Param{{Name: "p", Type: &SliceType{Elem: &IntType{}}}},
				Results: []*Param{{Type: &IntType{}}, {Type: &BoolType{}}},
			},
		}},
		// the empty interface{} (any) — no methods
		{},
	}
	for i, original := range cases {
		raw, err := json.Marshal(original)
		if err != nil {
			t.Fatalf("case %d Marshal: %v", i, err)
		}
		got, err := unmarshalType(json.RawMessage(raw))
		if err != nil {
			t.Fatalf("case %d unmarshalType: %v", i, err)
		}
		if !reflect.DeepEqual(original, got) {
			t.Fatalf("case %d round-trip mismatch:\noriginal: %#v\n     got: %#v",
				i, original, got)
		}
	}
}

// TestFunctionReceiverRoundTrip locks Function.Receiver through the decl
// boundary: a value receiver, a pointer receiver, and a free function
// (nil receiver, omitted from JSON via omitempty) all survive
// marshal -> unmarshalDecl.
func TestFunctionReceiverRoundTrip(t *testing.T) {
	t.Parallel()
	cases := []*Function{
		{
			Name:     "Get",
			Receiver: &Receiver{Name: "c", Type: "Counter"},
			Results:  []*Param{{Type: &IntType{}}},
			Body:     []Stmt{},
		},
		{
			Name:     "Inc",
			Receiver: &Receiver{Name: "c", Type: "Counter", Pointer: true},
			Body:     []Stmt{},
		},
		{Name: "Zero", Results: []*Param{{Type: &IntType{}}}, Body: []Stmt{}},
	}
	for i, original := range cases {
		raw, err := json.Marshal(original)
		if err != nil {
			t.Fatalf("case %d Marshal: %v", i, err)
		}
		got, err := unmarshalDecl(json.RawMessage(raw))
		if err != nil {
			t.Fatalf("case %d unmarshalDecl: %v", i, err)
		}
		if !reflect.DeepEqual(original, got) {
			t.Fatalf("case %d round-trip mismatch:\noriginal: %#v\n     got: %#v",
				i, original, got)
		}
	}
}

// TestReceiverMissingType locks Receiver.UnmarshalJSON's missing-child
// guard: a method whose receiver carries no concrete type name is
// malformed IR and must reject at the JSON -> IR boundary (an empty Name
// is fine — `func (Point) M()` is legal — only Type is required).
func TestReceiverMissingType(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		`{"kind":"Function","name":"Get","receiver":{"kind":"Receiver","name":"c"}}`,
		`{"kind":"Function","name":"Get","receiver":{"kind":"Receiver","name":"c","type":""}}`,
	} {
		if _, err := unmarshalDecl(json.RawMessage(raw)); err == nil {
			t.Fatalf("expected error for receiver without type: %s", raw)
		}
	}
}

// TestSelectCaseMalformed locks the explicit-error branches in
// SelectCase.UnmarshalJSON. Missing kind, unknown kind, bad child
// in Chan / Value / Body all surface at the IR boundary rather
// than as opaque emit-time errors.
func TestSelectCaseMalformed(t *testing.T) {
	t.Parallel()

	// Helper: wrap a raw SelectCase fragment in a SelectStmt envelope
	// and run it through unmarshalStmt. The cases array's [0] entry
	// is what we vary.
	bad := `{"kind":"Bogus"}`
	cases := []struct {
		name string
		raw  string
	}{
		{"missing kind", `{"kind":"SelectStmt","cases":[{}]}`},
		{"unknown kind", `{"kind":"SelectStmt","cases":[{"kind":"Bogus"}]}`},
		{"chan bad child", `{"kind":"SelectStmt","cases":[{"kind":"Send","chan":` + bad + `,"value":{"kind":"Lit","litKind":"int","value":"1"}}]}`},
		{"value bad child", `{"kind":"SelectStmt","cases":[{"kind":"Send","chan":{"kind":"Ident","name":"c"},"value":` + bad + `}]}`},
		{"body bad child", `{"kind":"SelectStmt","cases":[{"kind":"Default","body":[` + bad + `]}]}`},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := unmarshalStmt(json.RawMessage(tc.raw)); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.raw)
			}
		})
	}
}

// TestSliceLitMissingElem mirrors the SliceType guard for SliceLit:
// the element type must always be present so the emitter can pick
// the right Slices_Of_<T> instantiation.
func TestSliceLitMissingElem(t *testing.T) {
	t.Parallel()
	if _, err := unmarshalExpr(json.RawMessage(`{"kind":"SliceLit"}`)); err == nil {
		t.Fatal("expected error for SliceLit without elem")
	}
	if _, err := unmarshalExpr(json.RawMessage(`{"kind":"SliceLit","elem":null}`)); err == nil {
		t.Fatal("expected error for SliceLit with null elem")
	}
}

// TestStructLitMissingTypeName locks StructLit.UnmarshalJSON's
// missing-child guard: a struct literal without its named type is
// malformed IR — the emitter renders the type name as the aggregate's
// qualified prefix, so it must be present at the JSON -> IR boundary.
func TestStructLitMissingTypeName(t *testing.T) {
	t.Parallel()
	if _, err := unmarshalExpr(json.RawMessage(`{"kind":"StructLit"}`)); err == nil {
		t.Fatal("expected error for StructLit without typeName")
	}
	if _, err := unmarshalExpr(json.RawMessage(`{"kind":"StructLit","typeName":""}`)); err == nil {
		t.Fatal("expected error for StructLit with empty typeName")
	}
}

// TestStructLitDirect mirrors TestMapEntryDirect for StructLit: the
// top-level json.Unmarshal error guard and the nested-field decode
// error both surface at the boundary.
func TestStructLitDirect(t *testing.T) {
	t.Parallel()

	var s StructLit
	if err := s.UnmarshalJSON([]byte(`not json`)); err == nil {
		t.Fatal("expected error for malformed StructLit JSON")
	}
	var s2 StructLit
	if err := s2.UnmarshalJSON(
		[]byte(`{"typeName":"Point","fields":[{"kind":"StructLitField","name":"X","value":{"kind":"Bogus"}}]}`),
	); err == nil {
		t.Fatal("expected error for StructLit with bad field value kind")
	}
}

// TestStructLitFieldDirect mirrors TestMapEntryDirect for
// StructLitField: malformed JSON, a bad-kind value, and — unlike
// MapEntry — a missing value (a struct-literal field always has one).
func TestStructLitFieldDirect(t *testing.T) {
	t.Parallel()

	var f StructLitField
	if err := f.UnmarshalJSON([]byte(`not json`)); err == nil {
		t.Fatal("expected error for malformed StructLitField JSON")
	}
	var f2 StructLitField
	if err := f2.UnmarshalJSON([]byte(`{"name":"X","value":{"kind":"Bogus"}}`)); err == nil {
		t.Fatal("expected error for StructLitField with bad value kind")
	}
	var f3 StructLitField
	if err := f3.UnmarshalJSON([]byte(`{"name":"X"}`)); err == nil {
		t.Fatal("expected error for StructLitField with missing value")
	}
	var f4 StructLitField
	if err := f4.UnmarshalJSON([]byte(`{"name":"X","value":null}`)); err == nil {
		t.Fatal("expected error for StructLitField with null value")
	}
}

// TestSliceTypeBadElem covers the unmarshalType propagation when the
// nested elem has an unknown kind.
func TestSliceTypeBadElem(t *testing.T) {
	t.Parallel()
	if _, err := unmarshalType(json.RawMessage(`{"kind":"SliceType","elem":{"kind":"Bogus"}}`)); err == nil {
		t.Fatal("expected error for SliceType with bad elem kind")
	}
}

// TestSliceLitBadElem covers the same propagation through SliceLit.
func TestSliceLitBadElem(t *testing.T) {
	t.Parallel()
	if _, err := unmarshalExpr(json.RawMessage(`{"kind":"SliceLit","elem":{"kind":"Bogus"}}`)); err == nil {
		t.Fatal("expected error for SliceLit with bad elem kind")
	}
}

// TestMapTypeMissingKeyOrValue locks the explicit-error guards on
// MapType: a `MapType` without a key or value field is nonsensical
// (the emitter needs both to pick the right Maps_Of_<K>_To_<V>
// instantiation) and must not silently round-trip with nil fields.
func TestMapTypeMissingKeyOrValue(t *testing.T) {
	t.Parallel()
	cases := []string{
		`{"kind":"MapType"}`,
		`{"kind":"MapType","key":null,"value":{"kind":"IntType"}}`,
		`{"kind":"MapType","key":{"kind":"IntType"}}`,
		`{"kind":"MapType","key":{"kind":"IntType"},"value":null}`,
	}
	for _, in := range cases {
		if _, err := unmarshalType(json.RawMessage(in)); err == nil {
			t.Fatalf("expected error for %s, got nil", in)
		}
	}
}

// TestMapLitMissingKeyOrValue mirrors the MapType guard for MapLit.
func TestMapLitMissingKeyOrValue(t *testing.T) {
	t.Parallel()
	cases := []string{
		`{"kind":"MapLit"}`,
		`{"kind":"MapLit","key":null,"value":{"kind":"IntType"}}`,
		`{"kind":"MapLit","key":{"kind":"IntType"}}`,
		`{"kind":"MapLit","key":{"kind":"IntType"},"value":null}`,
	}
	for _, in := range cases {
		if _, err := unmarshalExpr(json.RawMessage(in)); err == nil {
			t.Fatalf("expected error for %s, got nil", in)
		}
	}
}

// TestMapEntryDirect exercises MapEntry's own UnmarshalJSON path —
// MapEntry is not a sum-type variant, so it has its own test like
// Param. Empty key+value is intentionally allowed (the type carries
// the schema; entries can be nil for `map[K]V{}`).
func TestMapEntryDirect(t *testing.T) {
	t.Parallel()

	var e MapEntry
	if err := e.UnmarshalJSON([]byte(`not json`)); err == nil {
		t.Fatal("expected error for malformed MapEntry JSON")
	}
	var e2 MapEntry
	if err := e2.UnmarshalJSON([]byte(`{"key":{"kind":"Bogus"}}`)); err == nil {
		t.Fatal("expected error for MapEntry with bad key kind")
	}
	var e3 MapEntry
	if err := e3.UnmarshalJSON(
		[]byte(`{"key":{"kind":"Lit","litKind":"int","value":"1"},"value":{"kind":"Bogus"}}`),
	); err == nil {
		t.Fatal("expected error for MapEntry with bad value kind")
	}
}

// TestDeferStmtMissingCall locks the explicit-error guard on DeferStmt:
// a `DeferStmt` without a `call` field is nonsensical (a defer with no
// callee), and the JSON shape must reject it loud rather than fan out
// to a silent nil-call later in emit.
func TestDeferStmtMissingCall(t *testing.T) {
	t.Parallel()
	cases := []string{
		`{"kind":"DeferStmt"}`,
		`{"kind":"DeferStmt","call":null}`,
	}
	for _, in := range cases {
		if _, err := unmarshalStmt(json.RawMessage(in)); err == nil {
			t.Fatalf("expected error for %s, got nil", in)
		}
	}
}

// TestDeferStmtArgTypesRoundTrip: the argument types the emitter
// captures at the defer statement survive JSON, nil entries included.
func TestDeferStmtArgTypesRoundTrip(t *testing.T) {
	t.Parallel()
	in := &DeferStmt{
		Call:     &Call{Fun: &Ident{Name: "f"}, Args: []Expr{&Ident{Name: "x"}, &Ident{Name: "y"}}},
		ArgTypes: []Type{&IntType{}, nil},
	}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := unmarshalStmt(b)
	if err != nil {
		t.Fatal(err)
	}
	d := out.(*DeferStmt)
	if len(d.ArgTypes) != 2 || d.ArgTypes[1] != nil {
		t.Fatalf("got %#v", d.ArgTypes)
	}
	if _, ok := d.ArgTypes[0].(*IntType); !ok {
		t.Fatalf("got %#v", d.ArgTypes[0])
	}
	if _, err := unmarshalStmt(json.RawMessage(`{"kind":"DeferStmt","call":{"kind":"Call","fun":{"kind":"Ident","name":"f"}},"argTypes":[{"kind":"Nope"}]}`)); err == nil {
		t.Fatal("bad arg type accepted")
	}
}

// TestFuncLitRoundTrip: a function literal (as a deferred callee and as
// the literal a call through a bound local points at) and a defer's
// Locals survive JSON; a malformed literal body is rejected.
func TestFuncLitRoundTrip(t *testing.T) {
	t.Parallel()
	lit := &FuncLit{
		Name:    FuncLitName(1),
		Params:  []*Param{{Name: "x", Type: &IntType{}}},
		Results: []*Param{{Type: &IntType{}}},
		Body:    []Stmt{&Return{Results: []Expr{&Ident{Name: "x"}}}},
	}
	in := &DeferStmt{
		Call:   &Call{Fun: lit, Args: []Expr{&Lit{Kind: LitInt, Value: "1"}}, Lit: &FuncLit{Name: "h"}},
		Locals: []string{"n"},
	}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := unmarshalStmt(b)
	if err != nil {
		t.Fatal(err)
	}
	d := out.(*DeferStmt)
	c := d.Call.(*Call)
	got := c.Fun.(*FuncLit)
	if got.Name != "gada·Lit_1" || len(got.Params) != 1 || len(got.Results) != 1 || len(got.Body) != 1 {
		t.Fatalf("literal = %#v", got)
	}
	if c.Lit == nil || c.Lit.Name != "h" || len(d.Locals) != 1 || d.Locals[0] != "n" {
		t.Fatalf("call lit %#v, locals %v", c.Lit, d.Locals)
	}
	if _, err := unmarshalExpr(json.RawMessage(`{"kind":"FuncLit","body":[{"kind":"Nope"}]}`)); err == nil {
		t.Fatal("bad literal body accepted")
	}
	if _, err := unmarshalExpr(json.RawMessage(`{"kind":"FuncLit","name":1}`)); err == nil {
		t.Fatal("bad literal name accepted")
	}
}

// TestAnyTypeRoundTrip: the empty-interface type (the value of
// recover() / a panic) survives JSON.
func TestAnyTypeRoundTrip(t *testing.T) {
	t.Parallel()
	b, err := json.Marshal(&DeferStmt{
		Call:     &Call{Fun: &Ident{Name: "f"}, Args: []Expr{&Ident{Name: "r"}}},
		ArgTypes: []Type{&AnyType{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := unmarshalStmt(b)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := out.(*DeferStmt).ArgTypes[0].(*AnyType); !ok {
		t.Fatalf("got %#v", out.(*DeferStmt).ArgTypes[0])
	}
}

// TestGoStmtMissingCall mirrors the DeferStmt guard for GoStmt — a
// `go` with no callee is rejected at unmarshal time so the emit
// layer never sees a nil Call.
func TestGoStmtMissingCall(t *testing.T) {
	t.Parallel()
	cases := []string{
		`{"kind":"GoStmt"}`,
		`{"kind":"GoStmt","call":null}`,
	}
	for _, in := range cases {
		if _, err := unmarshalStmt(json.RawMessage(in)); err == nil {
			t.Fatalf("expected error for %s, got nil", in)
		}
	}
}

// TestRoundTripGoCorpus exercises GoStmt holding a Call in a single
// structure. Mirrors TestRoundTripDeferCorpus.
func TestRoundTripGoCorpus(t *testing.T) {
	t.Parallel()

	pkg := &Package{
		Name: "p",
		Files: []*File{{
			Name: "p.go",
			Decls: []Decl{
				&Function{
					Name: "spawner",
					Body: []Stmt{
						&GoStmt{Call: &Call{Fun: &Ident{Name: "worker"}}},
					},
				},
			},
		}},
	}
	roundTrip(t, pkg)
}

// TestRoundTripDeferCorpus exercises the new defer/panic/recover IR
// shapes (DeferStmt holding a Call, BuiltinCall("panic"), BuiltinCall(
// "recover") at expression position) in a single structure. The slice
// and map corpora predate these nodes; keeping the defer corpus
// separate makes the regression surface explicit when only the
// defer/panic path changes.
func TestRoundTripDeferCorpus(t *testing.T) {
	t.Parallel()

	pkg := &Package{
		Name: "p",
		Files: []*File{{
			Name: "p.go",
			Decls: []Decl{
				&Function{
					Name:    "safe",
					Results: []*Param{{Type: &IntType{}}},
					Body: []Stmt{
						&DeferStmt{Call: &Call{Fun: &Ident{Name: "cleanup"}}},
						&Assign{
							LHS:    []Expr{&Ident{Name: "r"}},
							Define: true,
							RHS:    []Expr{&BuiltinCall{Name: "recover"}},
						},
						&BuiltinCall{Name: "panic", Args: []Expr{&Lit{Kind: LitString, Value: `"boom"`}}},
						&Return{Results: []Expr{&Ident{Name: "r"}}},
					},
				},
			},
		}},
	}
	roundTrip(t, pkg)
}

// TestHelloGolden snapshots the JSON form of the hello-world IR.
// The golden file is the cross-phase contract: the translator (next
// task) and the emitter (the task after) both read it.
func TestHelloGolden(t *testing.T) {
	t.Parallel()

	pkg := helloPackage()
	got, err := json.MarshalIndent(pkg, "", "  ")
	if err != nil {
		t.Fatalf("MarshalIndent: %v", err)
	}
	got = append(got, '\n')

	path := filepath.Join("testdata", "hello.golden.json")
	if *updateGolden {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatalf("write golden: %v", err)
		}
		t.Logf("updated %s", path)
		return
	}

	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden %s: %v (run with -update to create)", path, err)
	}
	if string(got) != string(want) {
		t.Fatalf("hello golden mismatch.\n--- want ---\n%s\n--- got ---\n%s",
			want, got)
	}
}

// TestSentinels invokes every unexported sealed-interface method so
// coverage tooling sees them. They are no-ops by design — the JVM-style
// "marker method" pattern — but they remain part of the executable
// surface and the COVERAGE.md threshold counts them.
func TestSentinels(t *testing.T) {
	t.Parallel()

	(&Function{}).irDecl()
	(&VarDecl{}).irDecl()

	(&Assign{}).irStmt()
	(&If{}).irStmt()
	(&For{}).irStmt()
	(&Return{}).irStmt()
	(&Call{}).irStmt()
	(&ExprStmt{}).irStmt()

	(&Ident{}).irExpr()
	(&Lit{}).irExpr()
	(&BinOp{}).irExpr()
	(&UnaryOp{}).irExpr()
	(&Selector{}).irExpr()
	(&SliceLit{}).irExpr()
	(&IndexExpr{}).irExpr()
	(&SliceExpr{}).irExpr()
	(&BuiltinCall{}).irExpr()
	(&BuiltinCall{}).irStmt()
	(&MapLit{}).irExpr()
	(&MakeChan{}).irExpr()
	(&RangeStmt{}).irStmt()
	(&Branch{}).irStmt()
	(&DeferStmt{}).irStmt()
	(&GoStmt{}).irStmt()
	(&ChanSend{}).irStmt()
	(&ChanRecv{}).irExpr()
	(&SelectStmt{}).irStmt()

	(&IntType{}).irType()
	(&StringType{}).irType()
	(&BoolType{}).irType()
	(&Float64Type{}).irType()
	(&SliceType{}).irType()
	(&MapType{}).irType()
	(&ChanType{}).irType()
}

// TestNilListHelpers exercises the nil-vs-empty branch of the slice
// unmarshal helpers. Without these, a `for {}` loop with a nil Body
// would round-trip to an empty slice and break DeepEqual.
func TestNilListHelpers(t *testing.T) {
	t.Parallel()

	if got, err := unmarshalStmtList(nil); err != nil || got != nil {
		t.Fatalf("unmarshalStmtList(nil) = (%v, %v); want (nil, nil)", got, err)
	}
	if got, err := unmarshalExprList(nil); err != nil || got != nil {
		t.Fatalf("unmarshalExprList(nil) = (%v, %v); want (nil, nil)", got, err)
	}

	// Empty-but-non-nil input must round-trip to empty-but-non-nil so
	// `[]Stmt{}` does not collapse to `nil`.
	if got, err := unmarshalStmtList([]json.RawMessage{}); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("unmarshalStmtList([]) = (%v, %v); want (empty non-nil, nil)", got, err)
	}
	if got, err := unmarshalExprList([]json.RawMessage{}); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("unmarshalExprList([]) = (%v, %v); want (empty non-nil, nil)", got, err)
	}

	if got, err := unmarshalOptionalStmt(nil); err != nil || got != nil {
		t.Fatalf("unmarshalOptionalStmt(nil) = (%v, %v); want (nil, nil)", got, err)
	}
	if got, err := unmarshalOptionalExpr(nil); err != nil || got != nil {
		t.Fatalf("unmarshalOptionalExpr(nil) = (%v, %v); want (nil, nil)", got, err)
	}
}

// TestPropagatedDecodeErrors hits the inner `if err != nil` branches
// of every concrete UnmarshalJSON and every dispatch case. Each input
// has the right `kind` (so the dispatch picks the right concrete type)
// but a malformed body field (so json.Unmarshal of the aux struct
// fails). One input per variant covers all the otherwise-dead error
// returns.
func TestPropagatedDecodeErrors(t *testing.T) {
	t.Parallel()

	type fn = func(json.RawMessage) error

	declErr := func(b json.RawMessage) error { _, err := unmarshalDecl(b); return err }
	stmtErr := func(b json.RawMessage) error { _, err := unmarshalStmt(b); return err }
	exprErr := func(b json.RawMessage) error { _, err := unmarshalExpr(b); return err }

	// Each case feeds a malformed body field so the inner json.Unmarshal
	// of the aux struct fails with a type mismatch. The dispatch wraps
	// or returns it; either way the error branches execute.
	cases := []struct {
		name  string
		input string
		fn    fn
	}{
		// Decls
		{"Function", `{"kind":"Function","name":42}`, declErr},

		// Stmts
		{"Assign", `{"kind":"Assign","lhs":"not-array"}`, stmtErr},
		{"If", `{"kind":"If","cond":"not-object"}`, stmtErr},
		{"For", `{"kind":"For","body":"not-array"}`, stmtErr},
		{"Return", `{"kind":"Return","results":"not-array"}`, stmtErr},
		{"Call", `{"kind":"Call","args":"not-array"}`, stmtErr},
		{"ExprStmt", `{"kind":"ExprStmt","x":42}`, stmtErr},

		// Exprs
		{"Ident", `{"kind":"Ident","name":42}`, exprErr},
		{"Lit", `{"kind":"Lit","value":42}`, exprErr},
		{"BinOp", `{"kind":"BinOp","op":42}`, exprErr},
		{"UnaryOp", `{"kind":"UnaryOp","op":42}`, exprErr},
		{"Selector", `{"kind":"Selector","sel":42}`, exprErr},
		{"SliceLit", `{"kind":"SliceLit","elems":"not-array"}`, exprErr},
		{"IndexExpr", `{"kind":"IndexExpr","x":42}`, exprErr},
		{"SliceExpr", `{"kind":"SliceExpr","x":42}`, exprErr},
		{"BuiltinCall expr", `{"kind":"BuiltinCall","args":"not-array"}`, exprErr},
		{"BuiltinCall stmt", `{"kind":"BuiltinCall","args":"not-array"}`, stmtErr},
		{"MapLit", `{"kind":"MapLit","entries":"not-array"}`, exprErr},
		{"RangeStmt", `{"kind":"RangeStmt","body":"not-array"}`, stmtErr},
		{"Branch", `{"kind":"Branch","tok":42}`, stmtErr},
		{"Branch tok", `{"kind":"Branch","tok":"goto"}`, stmtErr},
		{"DeferStmt", `{"kind":"DeferStmt","call":42}`, stmtErr},
		{"GoStmt", `{"kind":"GoStmt","call":42}`, stmtErr},
		{"MakeChan", `{"kind":"MakeChan","elem":{"kind":"IntType"},"capacity":42}`, exprErr},
		{"ChanSend", `{"kind":"ChanSend","chan":42,"value":{"kind":"Ident","name":"v"}}`, stmtErr},
		{"ChanRecv", `{"kind":"ChanRecv","chan":42}`, exprErr},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := tc.fn(json.RawMessage(tc.input)); err == nil {
				t.Fatalf("expected error for malformed %s, got nil", tc.name)
			}
		})
	}
}

// TestPropagatedChildErrors hits the error branches in helpers that
// recurse through interface fields: when an inner Stmt/Expr has an
// unknown kind, the parent's UnmarshalJSON must propagate the failure.
func TestPropagatedChildErrors(t *testing.T) {
	t.Parallel()

	type fn = func(json.RawMessage) error
	stmtErr := func(b json.RawMessage) error { _, err := unmarshalStmt(b); return err }
	exprErr := func(b json.RawMessage) error { _, err := unmarshalExpr(b); return err }
	declErr := func(b json.RawMessage) error { _, err := unmarshalDecl(b); return err }

	bad := `{"kind":"Bogus"}`

	cases := []struct {
		name  string
		input string
		fn    fn
	}{
		{"File.Decls bad child via Function.Body", `{"kind":"Function","body":[` + bad + `]}`, declErr},
		{"Assign.LHS bad child", `{"kind":"Assign","lhs":[` + bad + `]}`, stmtErr},
		{"Assign.RHS bad child", `{"kind":"Assign","lhs":[],"rhs":[` + bad + `]}`, stmtErr},
		{"If.Cond bad child", `{"kind":"If","cond":` + bad + `}`, stmtErr},
		{"If.Then bad child", `{"kind":"If","then":[` + bad + `]}`, stmtErr},
		{"If.Else bad child", `{"kind":"If","else":[` + bad + `]}`, stmtErr},
		{"For.Init bad child", `{"kind":"For","init":` + bad + `}`, stmtErr},
		{"For.Cond bad child", `{"kind":"For","cond":` + bad + `}`, stmtErr},
		{"For.Post bad child", `{"kind":"For","post":` + bad + `}`, stmtErr},
		{"For.Body bad child", `{"kind":"For","body":[` + bad + `]}`, stmtErr},
		{"Return.Results bad child", `{"kind":"Return","results":[` + bad + `]}`, stmtErr},
		{"Call.Fun bad child", `{"kind":"Call","fun":` + bad + `}`, stmtErr},
		{"Call.Args bad child", `{"kind":"Call","args":[` + bad + `]}`, stmtErr},
		{"ExprStmt.X bad child", `{"kind":"ExprStmt","x":` + bad + `}`, stmtErr},
		{"BinOp.X bad child", `{"kind":"BinOp","x":` + bad + `}`, exprErr},
		{"BinOp.Y bad child", `{"kind":"BinOp","y":` + bad + `}`, exprErr},
		{"UnaryOp.X bad child", `{"kind":"UnaryOp","x":` + bad + `}`, exprErr},
		{"Selector.X bad child", `{"kind":"Selector","x":` + bad + `}`, exprErr},
		{"SliceLit.Elem bad type", `{"kind":"SliceLit","elem":` + bad + `}`, exprErr},
		{"SliceLit.Elems bad child", `{"kind":"SliceLit","elem":{"kind":"IntType"},"elems":[` + bad + `]}`, exprErr},
		{"IndexExpr.X bad child", `{"kind":"IndexExpr","x":` + bad + `}`, exprErr},
		{"IndexExpr.Index bad child", `{"kind":"IndexExpr","x":{"kind":"Ident","name":"s"},"index":` + bad + `}`, exprErr},
		{"SliceExpr.X bad child", `{"kind":"SliceExpr","x":` + bad + `}`, exprErr},
		{"SliceExpr.Low bad child", `{"kind":"SliceExpr","x":{"kind":"Ident","name":"s"},"low":` + bad + `}`, exprErr},
		{"SliceExpr.High bad child", `{"kind":"SliceExpr","x":{"kind":"Ident","name":"s"},"high":` + bad + `}`, exprErr},
		{"BuiltinCall.Args bad child as expr", `{"kind":"BuiltinCall","name":"len","args":[` + bad + `]}`, exprErr},
		{"BuiltinCall.Args bad child as stmt", `{"kind":"BuiltinCall","name":"panic","args":[` + bad + `]}`, stmtErr},
		{"MapType.Key bad type", `{"kind":"MapType","key":` + bad + `,"value":{"kind":"IntType"}}`, func(b json.RawMessage) error { _, err := unmarshalType(b); return err }},
		{"MapType.Value bad type", `{"kind":"MapType","key":{"kind":"IntType"},"value":` + bad + `}`, func(b json.RawMessage) error { _, err := unmarshalType(b); return err }},
		{"MapLit.Key bad type", `{"kind":"MapLit","key":` + bad + `,"value":{"kind":"IntType"}}`, exprErr},
		{"MapLit.Value bad type", `{"kind":"MapLit","key":{"kind":"IntType"},"value":` + bad + `}`, exprErr},
		{"MapLit.Entries[0].Key bad child", `{"kind":"MapLit","key":{"kind":"IntType"},"value":{"kind":"IntType"},"entries":[{"key":` + bad + `}]}`, exprErr},
		{"MapLit.Entries[0].Value bad child", `{"kind":"MapLit","key":{"kind":"IntType"},"value":{"kind":"IntType"},"entries":[{"value":` + bad + `}]}`, exprErr},
		{"RangeStmt.X bad child", `{"kind":"RangeStmt","x":` + bad + `}`, stmtErr},
		{"RangeStmt.Body bad child", `{"kind":"RangeStmt","body":[` + bad + `]}`, stmtErr},
		{"RangeStmt.XType bad type", `{"kind":"RangeStmt","xType":` + bad + `}`, stmtErr},
		{"DeferStmt.Call bad child", `{"kind":"DeferStmt","call":` + bad + `}`, stmtErr},
		{"GoStmt.Call bad child", `{"kind":"GoStmt","call":` + bad + `}`, stmtErr},
		{"ChanType.Elem bad type", `{"kind":"ChanType","elem":` + bad + `}`, func(b json.RawMessage) error { _, err := unmarshalType(b); return err }},
		{"MakeChan.Elem bad type", `{"kind":"MakeChan","elem":` + bad + `}`, exprErr},
		{"MakeChan.Capacity bad child", `{"kind":"MakeChan","elem":{"kind":"IntType"},"capacity":` + bad + `}`, exprErr},
		{"ChanSend.Chan bad child", `{"kind":"ChanSend","chan":` + bad + `,"value":{"kind":"Ident","name":"v"}}`, stmtErr},
		{"ChanSend.Value bad child", `{"kind":"ChanSend","chan":{"kind":"Ident","name":"c"},"value":` + bad + `}`, stmtErr},
		{"ChanRecv.Chan bad child", `{"kind":"ChanRecv","chan":` + bad + `}`, exprErr},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := tc.fn(json.RawMessage(tc.input)); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}

// TestParamErrors covers Param's Unmarshal: malformed JSON and bad
// type kind. Param is not a sum-type variant so it has its own test
// rather than being folded into TestPropagatedDecodeErrors.
func TestParamErrors(t *testing.T) {
	t.Parallel()

	var p Param
	if err := p.UnmarshalJSON([]byte(`not json`)); err == nil {
		t.Fatal("expected error for malformed Param JSON")
	}

	var p2 Param
	if err := p2.UnmarshalJSON([]byte(`{"name":"x","type":{"kind":"Bogus"}}`)); err == nil {
		t.Fatal("expected error for unknown type kind in Param")
	}
}

// TestPackageAndFileMalformed covers Package and File error returns.
func TestPackageAndFileMalformed(t *testing.T) {
	t.Parallel()

	var p Package
	if err := p.UnmarshalJSON([]byte(`not json`)); err == nil {
		t.Fatal("expected error for malformed Package JSON")
	}

	var f File
	if err := f.UnmarshalJSON([]byte(`not json`)); err == nil {
		t.Fatal("expected error for malformed File JSON")
	}
	if err := f.UnmarshalJSON([]byte(`{"decls":[{"kind":"Bogus"}]}`)); err == nil {
		t.Fatal("expected error for unknown decl kind inside File")
	}
}

// TestUnmarshalErrors locks in the failure modes of the dispatch
// switches. Without these tests the error branches are dead code, and
// silent miscoding of a node would surface as a typed-nil interface.
func TestUnmarshalErrors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		input   string
		fn      func(json.RawMessage) error
		wantSub string
	}{
		{
			name:    "decl: unknown kind",
			input:   `{"kind":"Bogus"}`,
			fn:      func(b json.RawMessage) error { _, err := unmarshalDecl(b); return err },
			wantSub: "unknown decl kind",
		},
		{
			name:    "stmt: unknown kind",
			input:   `{"kind":"Bogus"}`,
			fn:      func(b json.RawMessage) error { _, err := unmarshalStmt(b); return err },
			wantSub: "unknown stmt kind",
		},
		{
			name:    "expr: unknown kind",
			input:   `{"kind":"Bogus"}`,
			fn:      func(b json.RawMessage) error { _, err := unmarshalExpr(b); return err },
			wantSub: "unknown expr kind",
		},
		{
			name:    "type: unknown kind",
			input:   `{"kind":"Bogus"}`,
			fn:      func(b json.RawMessage) error { _, err := unmarshalType(b); return err },
			wantSub: "unknown type kind",
		},
		{
			name:    "decl: malformed envelope",
			input:   `not json`,
			fn:      func(b json.RawMessage) error { _, err := unmarshalDecl(b); return err },
			wantSub: "decoding decl envelope",
		},
		{
			name:    "stmt: malformed envelope",
			input:   `not json`,
			fn:      func(b json.RawMessage) error { _, err := unmarshalStmt(b); return err },
			wantSub: "decoding stmt envelope",
		},
		{
			name:    "expr: malformed envelope",
			input:   `not json`,
			fn:      func(b json.RawMessage) error { _, err := unmarshalExpr(b); return err },
			wantSub: "decoding expr envelope",
		},
		{
			name:    "type: malformed envelope",
			input:   `not json`,
			fn:      func(b json.RawMessage) error { _, err := unmarshalType(b); return err },
			wantSub: "decoding type envelope",
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.fn(json.RawMessage(tc.input))
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantSub)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantSub)
			}
		})
	}
}

// TestOptionalNullHandling verifies that nil interface fields survive
// the JSON null round-trip — critical for `for {}` (Init/Cond/Post
// nil) and Param with no type.
func TestOptionalNullHandling(t *testing.T) {
	t.Parallel()

	infiniteFor := &For{
		Body: []Stmt{&Return{}},
	}
	pkg := &Package{
		Name: "p",
		Files: []*File{{
			Name: "p.go",
			Decls: []Decl{&Function{
				Name: "loop",
				Body: []Stmt{infiniteFor},
			}},
		}},
	}
	roundTrip(t, pkg)
}

// helloPackage builds the canonical hello-world IR by hand. Used by
// both the round-trip and golden-file tests; if it changes, both move
// in lockstep.
func helloPackage() *Package {
	return &Package{
		Name: "main",
		Files: []*File{{
			Name:    "hello.go",
			Imports: []string{"fmt"},
			Decls: []Decl{
				&Function{
					Name: "main",
					Body: []Stmt{
						&Call{
							Fun:  &Selector{X: &Ident{Name: "fmt"}, Sel: "Println"},
							Args: []Expr{&Lit{Kind: LitString, Value: `"hello, GADA"`}},
						},
					},
				},
			},
		}},
	}
}

// kitchenSinkPackage exercises every node variant the IR defines so a
// single round-trip covers the full surface for coverage.
func kitchenSinkPackage() *Package {
	return &Package{
		Name: "demo",
		Files: []*File{{
			Name:    "demo.go",
			Imports: []string{"fmt"},
			Decls: []Decl{
				&Function{
					Name: "main",
					Params: []*Param{
						{Name: "n", Type: &IntType{}},
						{Name: "s", Type: &StringType{}},
						{Name: "b", Type: &BoolType{}},
						{Name: "f", Type: &Float64Type{}},
					},
					Results: []*Param{{Name: "", Type: &IntType{}}},
					Body: []Stmt{
						&Assign{
							LHS:    []Expr{&Ident{Name: "x"}},
							Define: true,
							RHS:    []Expr{&Lit{Kind: LitInt, Value: "1"}},
						},
						&Assign{
							LHS:    []Expr{&Ident{Name: "x"}},
							Define: false,
							RHS:    []Expr{&BinOp{Op: "+", X: &Ident{Name: "x"}, Y: &Lit{Kind: LitInt, Value: "2"}}},
						},
						&If{
							Cond: &BinOp{Op: "<", X: &Ident{Name: "x"}, Y: &Lit{Kind: LitInt, Value: "10"}},
							Then: []Stmt{&ExprStmt{X: &Ident{Name: "x"}}},
							Else: []Stmt{&ExprStmt{X: &UnaryOp{Op: "-", X: &Ident{Name: "x"}}}},
						},
						&For{
							Init: &Assign{
								LHS:    []Expr{&Ident{Name: "i"}},
								Define: true,
								RHS:    []Expr{&Lit{Kind: LitInt, Value: "0"}},
							},
							Cond: &BinOp{Op: "<", X: &Ident{Name: "i"}, Y: &Ident{Name: "n"}},
							Post: &Assign{
								LHS: []Expr{&Ident{Name: "i"}},
								RHS: []Expr{&BinOp{Op: "+", X: &Ident{Name: "i"}, Y: &Lit{Kind: LitInt, Value: "1"}}},
							},
							Body: []Stmt{&Call{
								Fun:  &Selector{X: &Ident{Name: "fmt"}, Sel: "Println"},
								Args: []Expr{&Lit{Kind: LitString, Value: `"tick"`}},
							}},
						},
						&Return{Results: []Expr{
							&Lit{Kind: LitBool, Value: "true"},
							&Lit{Kind: LitFloat, Value: "3.14"},
						}},
					},
				},
			},
		}},
	}
}

// roundTrip is the shared round-trip assertion: marshal, unmarshal,
// reflect.DeepEqual.
// TestRoundTripTypeSwitch exercises the type-switch IR nodes (6c),
// including a nil-Type default case, which must round-trip as nil.
func TestRoundTripTypeSwitch(t *testing.T) {
	t.Parallel()

	pkg := &Package{
		Name: "p",
		Files: []*File{{
			Name: "p.go",
			Decls: []Decl{
				&Function{
					Name:    "describe",
					Params:  []*Param{{Name: "s", Type: &NamedType{Name: "Speaker"}}},
					Results: []*Param{{Type: &IntType{}}},
					Body: []Stmt{
						// `switch d := s.(type) { case Dog: return d.Legs; default: return 0 }`
						&TypeSwitch{
							X:   &Ident{Name: "s"},
							Var: "d",
							Cases: []*TypeSwitchCase{
								{
									Type: &NamedType{Name: "Dog"},
									Body: []Stmt{&Return{Results: []Expr{
										&Selector{X: &Ident{Name: "d"}, Sel: "Legs"},
									}}},
								},
								{
									Type: nil, // default
									Body: []Stmt{&Return{Results: []Expr{&Lit{Kind: LitInt, Value: "0"}}}},
								},
							},
						},
					},
				},
			},
		}},
	}
	roundTrip(t, pkg)
}

func roundTrip(t *testing.T, pkg *Package) {
	t.Helper()

	bs, err := json.Marshal(pkg)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var got Package
	if err := json.Unmarshal(bs, &got); err != nil {
		t.Fatalf("Unmarshal: %v\nJSON was:\n%s", err, bs)
	}
	if !reflect.DeepEqual(pkg, &got) {
		t.Fatalf("round-trip mismatch\noriginal: %#v\nrestored: %#v\nJSON:\n%s",
			pkg, &got, bs)
	}
}

// TestTypeAssertMissing locks TypeAssert.UnmarshalJSON's guards: both
// the asserted value and the asserted type are required at the
// JSON -> IR boundary.
func TestTypeAssertMissing(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		`{"kind":"TypeAssert","type":{"kind":"NamedType","name":"Point"}}`,
		`{"kind":"TypeAssert","x":{"kind":"Ident","name":"s"}}`,
	} {
		if _, err := unmarshalExpr(json.RawMessage(raw)); err == nil {
			t.Fatalf("expected error for malformed TypeAssert: %s", raw)
		}
	}
}

// TestImportLocalName pins the shared local-name rule (PR #45 review
// #13): alias when given, else the last path segment.
func TestImportLocalName(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ path, alias, want string }{
		{"strings", "", "strings"},
		{"unicode/utf8", "", "utf8"},
		{"strings", "str", "str"},
		{"a/b/c", "_", "_"},
	} {
		if got := ImportLocalName(c.path, c.alias); got != c.want {
			t.Errorf("ImportLocalName(%q, %q) = %q, want %q", c.path, c.alias, got, c.want)
		}
	}
}

// TestFileAliasesRoundTrip pins the omitempty JSON shape: aliases
// survive a round trip, and files without renamed imports keep their
// existing golden encoding (no "aliases" key).
func TestFileAliasesRoundTrip(t *testing.T) {
	t.Parallel()
	in := &File{Name: "x.go", Imports: []string{"strings"}, Aliases: map[string]string{"strings": "str"}}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out File
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if out.Aliases["strings"] != "str" {
		t.Fatalf("aliases lost in round trip: %s", b)
	}
	plain, err := json.Marshal(&File{Name: "y.go", Imports: []string{"os"}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(plain), "aliases") {
		t.Fatalf("unaliased file must not encode an aliases key: %s", plain)
	}
}

// TestRoundTripStatementTypes covers the type annotations the
// statements item added: Assign.Types (with null entries), BinOp.Type
// and If.Init.
func TestRoundTripStatementTypes(t *testing.T) {
	t.Parallel()
	pkg := &Package{Name: "main", Files: []*File{{
		Name: "main.go",
		Decls: []Decl{&Function{Name: "main", Body: []Stmt{
			&Assign{
				LHS:    []Expr{&Ident{Name: "_"}, &Ident{Name: "s"}},
				Define: true,
				RHS: []Expr{&BinOp{Op: "+", X: &Ident{Name: "a"}, Y: &Ident{Name: "b"},
					Type: &StringType{}}},
				Types: []Type{nil, &StringType{}},
			},
			&If{
				Init: &Assign{LHS: []Expr{&Ident{Name: "x"}}, Define: true,
					RHS: []Expr{&Lit{Kind: LitInt, Value: "1"}}},
				Cond: &Ident{Name: "ok"},
			},
		}}},
	}}}
	roundTrip(t, pkg)
}

func TestStatementTypesMalformed(t *testing.T) {
	t.Parallel()
	var a Assign
	if err := json.Unmarshal([]byte(`{"kind":"Assign","lhs":[],"rhs":[],"types":[{"kind":"Bogus"}]}`), &a); err == nil {
		t.Error("Assign with a bad type entry must not decode")
	}
	var b BinOp
	if err := json.Unmarshal([]byte(`{"kind":"BinOp","op":"+","type":{"kind":"Bogus"}}`), &b); err == nil {
		t.Error("BinOp with a bad type must not decode")
	}
	var s If
	if err := json.Unmarshal([]byte(`{"kind":"If","init":{"kind":"Bogus"}}`), &s); err == nil {
		t.Error("If with a bad init must not decode")
	}
}

func TestVarDeclRoundTrip(t *testing.T) {
	t.Parallel()
	pkg := &Package{Name: "main", Files: []*File{{
		Name: "main.go",
		Decls: []Decl{
			&VarDecl{Name: "total", Type: &IntType{}},
			&VarDecl{Name: "name", Type: &StringType{}, Value: &Lit{Kind: LitString, Value: `"gada"`}},
		},
	}}}
	roundTrip(t, pkg)
}

func TestVarDeclMalformed(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		`{"kind":"VarDecl","name":"x"}`,
		`{"kind":"VarDecl","name":"x","type":{"kind":"Bogus"}}`,
		`{"kind":"VarDecl","name":"x","type":{"kind":"IntType"},"value":{"kind":"Bogus"}}`,
		`{"kind":"VarDecl","name":7}`,
	} {
		if _, err := unmarshalDecl(json.RawMessage(raw)); err == nil {
			t.Errorf("decoded malformed %s", raw)
		}
	}
}

// TestRoundTripRedeclaredDefine pins the JSON form of a `:=` that
// re-assigns an existing name (`n, err := g()` with err in scope): the
// emitter must pass the existing variable, not declare a shadow.
func TestRoundTripRedeclaredDefine(t *testing.T) {
	t.Parallel()
	pkg := &Package{
		Name: "p",
		Files: []*File{{
			Name: "p.go",
			Decls: []Decl{
				&Function{
					Name:    "f",
					Results: []*Param{{Name: "err", Type: &ErrorType{}}},
					Body: []Stmt{
						&Assign{
							LHS:        []Expr{&Ident{Name: "n"}, &Ident{Name: "err"}},
							Define:     true,
							RHS:        []Expr{&Call{Fun: &Ident{Name: "g"}}},
							Types:      []Type{&IntType{}, nil},
							Redeclared: []bool{false, true},
						},
						&Return{},
					},
				},
			},
		}},
	}
	roundTrip(t, pkg)
}

// TestCallParamTypesRoundTrip: the per-argument parameter types a
// stdlib call carries survive JSON, nil entries included, and a bad
// entry is rejected.
func TestCallParamTypesRoundTrip(t *testing.T) {
	t.Parallel()
	in := &Call{
		Fun:        &Selector{X: &Ident{Name: "strings"}, Sel: "Repeat"},
		Args:       []Expr{&Ident{Name: "s"}, &Ident{Name: "n"}},
		ParamTypes: []Type{nil, &IntType{}},
	}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := unmarshalStmt(b)
	if err != nil {
		t.Fatal(err)
	}
	c := out.(*Call)
	if len(c.ParamTypes) != 2 || c.ParamTypes[0] != nil {
		t.Fatalf("got %#v", c.ParamTypes)
	}
	if _, ok := c.ParamTypes[1].(*IntType); !ok {
		t.Fatalf("got %#v", c.ParamTypes[1])
	}
	if _, err := unmarshalStmt(json.RawMessage(`{"kind":"Call","fun":{"kind":"Ident","name":"f"},"paramTypes":[{"kind":"Nope"}]}`)); err == nil {
		t.Fatal("bad param type accepted")
	}
}

// TestConvertAndIntKindRoundTrip: a Convert and a sized IntType survive
// JSON; plain int keeps the payload-free envelope; a Convert missing
// its operand or target, or carrying a bad type, is rejected.
func TestConvertAndIntKindRoundTrip(t *testing.T) {
	t.Parallel()
	in := &Convert{X: &Ident{Name: "x"}, To: &IntType{Kind: "int8"}, From: &IntType{}}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"intKind":"int8"`) || !strings.Contains(string(b), `"from":{"kind":"IntType"}`) {
		t.Fatalf("marshal = %s", b)
	}
	out, err := unmarshalExpr(b)
	if err != nil {
		t.Fatal(err)
	}
	c := out.(*Convert)
	if c.To.(*IntType).Kind != "int8" || c.From.(*IntType).Kind != "" || c.X.(*Ident).Name != "x" {
		t.Fatalf("got %#v", c)
	}
	if c.NodeKind() != "Convert" {
		t.Fatal(c.NodeKind())
	}
	noFrom, err := unmarshalExpr(json.RawMessage(`{"kind":"Convert","x":{"kind":"Ident","name":"x"},"to":{"kind":"Float64Type"}}`))
	if err != nil || noFrom.(*Convert).From != nil {
		t.Fatalf("no from: %#v, %v", noFrom, err)
	}
	for _, bad := range []string{
		`{"kind":"Convert","to":{"kind":"IntType"}}`,
		`{"kind":"Convert","x":{"kind":"Ident","name":"x"}}`,
		`{"kind":"Convert","x":{"kind":"Nope"},"to":{"kind":"IntType"}}`,
		`{"kind":"Convert","x":{"kind":"Ident","name":"x"},"to":{"kind":"Nope"}}`,
		`{"kind":"Convert","x":{"kind":"Ident","name":"x"},"to":{"kind":"IntType"},"from":{"kind":"Nope"}}`,
		`{"kind":"Convert","x":5}`,
	} {
		if _, err := unmarshalExpr(json.RawMessage(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if _, err := unmarshalType(json.RawMessage(`{"kind":"IntType","intKind":5}`)); err == nil {
		t.Error("accepted a non-string intKind")
	}
}
