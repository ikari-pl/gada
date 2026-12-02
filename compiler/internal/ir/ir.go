// Package ir defines the GADA intermediate representation: a small,
// typed tree sitting between the Go AST consumer (compiler/internal/translate)
// and the Ada source emitter (compiler/internal/emit).
//
// Phase 1 scope is deliberately narrow — only the constructs needed by
// the `hello, GADA` corpus and the nine other small fixtures listed in
// roadmap/01-minimal-transpiler.md. Each later phase widens the IR; the
// JSON form is the contract that lets golden-file tests catch accidental
// drift in either direction.
//
// Design notes:
//
//   - Sum types (Decl, Stmt, Expr, Type) are sealed Go interfaces. The
//     unexported sentinel method (ir<X>()) prevents non-IR types from
//     pretending to be IR nodes; the `NodeKind() string` method gives
//     every node a stable JSON discriminator.
//   - Each concrete node implements both MarshalJSON and UnmarshalJSON.
//     Marshal embeds the discriminator inline as `"kind":"<NodeName>"`;
//     Unmarshal ignores the kind field on its own type and dispatches
//     via unmarshalDecl/Stmt/Expr/Type for any interface-typed field.
//   - Slice fields preserve nil-vs-empty distinction across round-trip
//     so `reflect.DeepEqual(orig, decoded)` holds for any well-formed
//     input.
package ir

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Package is the top-level IR node: one Go package becomes one Ada
// compilation context. Files are kept distinct because the emitter
// produces one Ada compilation unit per Go file.
type Package struct {
	Name  string
	Files []*File
}

// File represents a single Go source file translated to IR.
type File struct {
	Name    string
	Imports []string
	// Aliases maps an import path to its local name, for renamed
	// imports only (`import str "strings"` → "strings": "str"). An
	// unaliased import's local name is its last path segment; use
	// ImportLocalName rather than reading this map directly.
	Aliases map[string]string
	Decls   []Decl
}

// Decl is the sealed interface for top-level declarations. Phase 1
// only needs Function; later phases will add Var, Const, Type.
type Decl interface {
	irDecl()
	NodeKind() string
}

// Function is a Go top-level `func` declaration.
type Function struct {
	Name     string
	Receiver *Receiver // nil for a free function; set for a method
	Params   []*Param
	Results  []*Param
	Body     []Stmt
}

// initFuncPrefix starts the hidden name of a package's `func init()`.
// `·` is not a Go identifier character, so no user function can carry
// it; the emitter's hidden-name mapping turns it into the Ada
// identifier Gada_Init_<n>.
const initFuncPrefix = "gada·Init_"

// InitFuncName is the IR name of the package's n-th `func init()`
// (1-based, in source order). Go allows any number of init funcs and
// forbids naming them, so each gets a distinct hidden name.
func InitFuncName(n int) string { return fmt.Sprintf("%s%d", initFuncPrefix, n) }

// IsInitFunc reports whether f is one of the package's init funcs.
func (f *Function) IsInitFunc() bool {
	return f.Receiver == nil && strings.HasPrefix(f.Name, initFuncPrefix)
}

func (*Function) irDecl()          {}
func (*Function) NodeKind() string { return "Function" }

// Receiver is a method's receiver: the variable name (may be "" for an
// unnamed receiver `func (Point) M()`), the *named type* the method is
// declared on, and whether it is a pointer receiver (`func (p *Point)
// M()`). The receiver type is held by name — that is all the structural
// satisfaction check (Phase 4 item 4c) needs to attach the method to its
// concrete type — so a method does not yet require a general named-type
// node in the type system.
type Receiver struct {
	Name    string
	Type    string
	Pointer bool
}

// TypeDecl is a Go `type N <underlying>` declaration (a defined type).
// Underlying is the type N is defined as: a *StructType for
// `type N struct { ... }`, or a scalar / composite (IntType,
// Float64Type, SliceType, …) for a named definition like
// `type Celsius float64`. The reflect layer (Phase 4) emits one
// Gada.Reflect.Register_Type per TypeDecl at module init.
type TypeDecl struct {
	Name       string
	Underlying Type
}

func (*TypeDecl) irDecl()          {}
func (*TypeDecl) NodeKind() string { return "TypeDecl" }

// VarDecl is one package-level `var` name. Type is the variable's Go
// type (from *types.Info); Value is its initialiser, nil for the zero
// value. `var a, b = 1, 2` yields one VarDecl per name. Package-level
// constants have no IR node: the translator inlines each use as a
// literal of the constant's value.
type VarDecl struct {
	Name  string
	Type  Type
	Value Expr
}

func (*VarDecl) irDecl() {}

// NodeKind implements Node.
func (*VarDecl) NodeKind() string { return "VarDecl" }

// Param is one parameter or named result.
//
// Phase 1 keeps it minimal: a name (possibly empty for unnamed
// returns) and a type. Variadic and blank-identifier parameters are
// out of scope until Phase 2.
type Param struct {
	Name string
	Type Type
}

// Stmt is the sealed interface for statements.
type Stmt interface {
	irStmt()
	NodeKind() string
}

// Assign covers both `=` (Define=false) and `:=` (Define=true).
// Multi-value assignments are represented by parallel LHS/RHS slices.
type Assign struct {
	LHS    []Expr
	Define bool
	RHS    []Expr
	// Types is parallel to LHS for a define: the Go type of each newly
	// declared name, resolved from *types.Info (nil entries for `_`,
	// for names the define re-assigns, and when translating without
	// info). The emitter falls back on it when it cannot type a `:=`
	// target from the RHS shape alone. For the plain `_ = expr` it
	// holds expr's type (the emitter evaluates expr into a throw-away
	// object of that type).
	Types []Type
	// Redeclared is parallel to LHS for a define: true for a name the
	// `:=` re-assigns rather than declares (Go's redeclaration rule,
	// `n, err := g()` with err already in the same scope — e.g. a
	// named result). Nil without *types.Info.
	Redeclared []bool
}

func (*Assign) irStmt()          {}
func (*Assign) NodeKind() string { return "Assign" }

// If is a Go `if`/`else` chain. `else if` is represented by Else
// containing a single nested If.
type If struct {
	// Init is the optional simple statement of `if init; cond {…}`
	// (nil when absent); names it declares scope over the whole chain.
	Init Stmt
	Cond Expr
	Then []Stmt
	Else []Stmt
}

func (*If) irStmt()          {}
func (*If) NodeKind() string { return "If" }

// For is the C-style three-clause loop. The bare `for {}` infinite
// form is represented with Init == nil, Cond == nil, Post == nil.
// Range loops are out of Phase 1 scope.
type For struct {
	Init Stmt
	Cond Expr
	Post Stmt
	Body []Stmt
}

func (*For) irStmt()          {}
func (*For) NodeKind() string { return "For" }

// Return carries zero or more result expressions.
type Return struct {
	Results []Expr
}

func (*Return) irStmt()          {}
func (*Return) NodeKind() string { return "Return" }

// Call is a function or method invocation. Statement position is the
// original use; Phase 5 adds expression position for stdlib package
// calls (`words := strings.Fields(s)`), where Fun is a Selector headed
// by a stdlib import name. ResultTypes carries the call's result types
// (resolved from *types.Info at translate time) so the emitter can
// declare `:=` targets — one entry for single-value calls, two for the
// `(T, error)` out-call shape (`data, err := os.ReadFile(p)`).
// ParamTypes, when set, holds the Go type of the parameter each Arg
// binds to (nil where the IR does not model it); the emitter uses it to
// convert at a runtime boundary, e.g. a Go `int` argument to a stdlib
// port that takes Ada Integer (ADR-0012 decision 6).
//
// Lit is set when Fun names a local bound once to a non-escaping
// function literal (`inc := func() {…}; inc()`): the callee's body is
// known, so the emitter can tell whether it calls recover() itself.
type Call struct {
	Fun         Expr
	Args        []Expr
	ResultTypes []Type
	ParamTypes  []Type
	Lit         *FuncLit
}

func (*Call) irStmt()          {}
func (*Call) irExpr()          {}
func (*Call) NodeKind() string { return "Call" }

// ExprStmt wraps a non-call expression used in statement position.
// Rare in practice but cheap to support and lets the AST translator
// stay total.
type ExprStmt struct {
	X Expr
}

func (*ExprStmt) irStmt()          {}
func (*ExprStmt) NodeKind() string { return "ExprStmt" }

// Expr is the sealed interface for expressions.
type Expr interface {
	irExpr()
	NodeKind() string
}

// Ident is a bare identifier reference.
type Ident struct {
	Name string
}

func (*Ident) irExpr()          {}
func (*Ident) NodeKind() string { return "Ident" }

// LitKind enumerates the basic literal categories Phase 1 understands.
type LitKind string

const (
	LitInt    LitKind = "int"
	LitString LitKind = "string"
	LitBool   LitKind = "bool"
	LitFloat  LitKind = "float64"
	LitNil    LitKind = "nil"
)

// Lit is a literal. Value is the canonical Go source form so the
// emitter can re-quote it deterministically (e.g. string literals
// keep their surrounding double-quotes; bools are "true"/"false").
type Lit struct {
	Kind  LitKind
	Value string
	// Type is the sized or unsigned integer kind of a folded typed
	// constant (`const c uint64 = 1<<64 - 1`), nil for an untyped
	// literal and for Go int. A use with no type context of its own
	// (an operand of fmt.Println) types the literal by it, so a value
	// outside Go int's range still resolves.
	Type Type
}

func (*Lit) irExpr()          {}
func (*Lit) NodeKind() string { return "Lit" }

// ZeroVal is the zero value of a declared type, produced by a
// no-initializer `var x T` (DeclStmt). Type is resolved from
// types.Info at translate time; the emitter declares the variable
// bare (protected types and records default-initialise).
type ZeroVal struct {
	Type Type
}

func (*ZeroVal) irExpr() {}

// NodeKind returns "ZeroVal".
func (*ZeroVal) NodeKind() string { return "ZeroVal" }

// BinOp is a binary operator expression. Op is the Go-source operator
// string (e.g. "+", "<", "&&"); the emitter translates to the Ada
// equivalent.
type BinOp struct {
	Op string
	X  Expr
	Y  Expr
	// Type is the operation's Go result type when *types.Info resolved
	// it (nil otherwise); the emitter needs it where the Ada operator
	// differs by operand type (string `+` is Ada `&`).
	Type Type
	// CountType is the Go type of a shift's count (`<<`, `>>`), nil
	// for other operators or without type information: the emitter
	// converts the count to the Natural that Shl/Shr take by it.
	CountType Type
}

func (*BinOp) irExpr()          {}
func (*BinOp) NodeKind() string { return "BinOp" }

// UnaryOp is a unary operator expression (e.g. "-x", "!ok").
type UnaryOp struct {
	Op string
	X  Expr
}

func (*UnaryOp) irExpr()          {}
func (*UnaryOp) NodeKind() string { return "UnaryOp" }

// Selector is a `pkg.Field` / `obj.Method` reference. Phase 1's only
// real use is `fmt.Println`; later phases generalise to arbitrary
// dotted access.
type Selector struct {
	X   Expr
	Sel string
}

func (*Selector) irExpr()          {}
func (*Selector) NodeKind() string { return "Selector" }

// SliceLit is a Go slice composite literal: `[]T{e1, e2, ...}`. Elem
// is the element type; Elems carries the (possibly empty) initialiser
// list. Used by Phase 2's slice-emission path to dispatch a single
// `Slices_Of_<T>.From_Array ([…])` call.
type SliceLit struct {
	Elem  Type
	Elems []Expr
}

func (*SliceLit) irExpr()          {}
func (*SliceLit) NodeKind() string { return "SliceLit" }

// MakeChan is Go `make (chan T, N)` and `make (chan T)` (the latter
// with Capacity == nil). Elem is the channel's element type, used by
// the emitter to pick the right `Channels_Of_<T>` instantiation.
// Capacity, when non-nil, is the buffer size; when nil, the runtime
// uses Bounded.Make (1) as the documented behavioural approximation
// for unbuffered channels (per gada-async-channels-bounded.ads § Make
// rationale: a future Channels.Synchronous package will lift this to
// proper rendezvous semantics; for now Bounded(1) preserves "send and
// receive must both be ready" almost everywhere bar zero-buffer
// races, which an unbuffered channel doesn't meaningfully expose
// anyway).
type MakeChan struct {
	Elem     Type
	Capacity Expr // nil for `make (chan T)` — see Channels.Bounded.Make doc
}

func (*MakeChan) irExpr()          {}
func (*MakeChan) NodeKind() string { return "MakeChan" }

// MakeSlice is Go `make ([]T, N)` and `make ([]T)` (the latter has a
// nil Len). Phase 7 adds it for `make ([]byte, N)` read buffers.
type MakeSlice struct {
	Elem Type
	Len  Expr // nil for `make ([]T)` — zero length
}

func (*MakeSlice) irExpr() {}

// NodeKind returns the JSON envelope tag for MakeSlice.
func (*MakeSlice) NodeKind() string { return "MakeSlice" }

// IndexExpr is `X[Index]`. The same node shape covers slice indexing
// (`s[i]`) and map lookup (`m[k]`); the emitter resolves the
// distinction by inspecting the static type of X via its declaration.
type IndexExpr struct {
	X     Expr
	Index Expr
}

func (*IndexExpr) irExpr()          {}
func (*IndexExpr) NodeKind() string { return "IndexExpr" }

// SliceExpr is `X[Low:High]`. Low or High may be nil to model the
// `s[:j]` / `s[i:]` / `s[:]` shapes; the emitter substitutes 0 for a
// missing Low and `Length(s)` for a missing High.
type SliceExpr struct {
	X    Expr
	Low  Expr
	High Expr
}

func (*SliceExpr) irExpr()          {}
func (*SliceExpr) NodeKind() string { return "SliceExpr" }

// MapEntry is one `K: V` pair inside a `MapLit`. Not a sum-type
// variant — has its own MarshalJSON/UnmarshalJSON pair like *Param.
type MapEntry struct {
	Key   Expr
	Value Expr
}

// MapLit is a Go map composite literal: `map[K]V{k1: v1, k2: v2}`.
// Key and Value carry the element types so the emitter can pick the
// right `Maps_Of_<K>_To_<V>` instantiation without re-walking the
// entries.
type MapLit struct {
	Key     Type
	Value   Type
	Entries []*MapEntry
}

func (*MapLit) irExpr()          {}
func (*MapLit) NodeKind() string { return "MapLit" }

// StructLitField is one field initialiser inside a StructLit. Name is
// the field name for a keyed literal (`X: 1`) and empty for a
// positional one (`1`). Go forbids mixing the two forms in a single
// composite literal, so a StructLit's fields are either all-named or
// all-unnamed. Not a sum-type variant — has its own
// MarshalJSON/UnmarshalJSON pair like *MapEntry.
type StructLitField struct {
	Name  string
	Value Expr
}

// StructLit is a Go struct composite literal: `T{X: 1, Y: 2}` (keyed)
// or `T{1, 2}` (positional). TypeName is the struct type's name; the
// emitter renders it as an Ada aggregate — `(X => 1, Y => 2)` for the
// keyed form, `(1, 2)` for the positional one, and `(null record)` for
// an empty struct.
type StructLit struct {
	TypeName string
	Fields   []*StructLitField
}

func (*StructLit) irExpr()          {}
func (*StructLit) NodeKind() string { return "StructLit" }

// RangeStmt is Go `for k, v := range x { ... }` (and the elided
// `for k := range x` / `for range x` shapes; empty KeyName/ValueName
// means the corresponding bound was absent or blank-identifier in
// the source). Define discriminates `:=` (true) from `=` (false).
//
// XType is the Go type of the range expression (from *types.Info:
// a MapType, SliceType, StringType, IntType for Go 1.22 range-over-int,
// or ChanType). It selects the iteration shape and types the bound
// names; nil without type information, when the emitter falls back to
// the type it tracks for an identifier X.
type RangeStmt struct {
	KeyName   string
	ValueName string
	Define    bool
	X         Expr
	XType     Type
	Body      []Stmt
}

func (*RangeStmt) irStmt()          {}
func (*RangeStmt) NodeKind() string { return "RangeStmt" }

// Branch is Go `break` or `continue` (Tok "break" / "continue") inside
// a loop. Label is the target loop's label; empty for the bare form.
type Branch struct {
	Tok   string
	Label string
}

func (*Branch) irStmt() {}

// NodeKind returns the JSON envelope tag for Branch.
func (*Branch) NodeKind() string { return "Branch" }

// DeferStmt is Go `defer f(args)`. Call captures the receiver and
// arguments at the defer site (Go's defer evaluates the call's
// arguments eagerly but executes the call itself at scope exit).
//
// Call is typed as Stmt so it can hold either `*ir.Call` (for
// `defer f()`) or `*ir.BuiltinCall` (for `defer panic(x)`). Go's
// grammar permits any call expression after `defer`; both concrete
// node types are Stmts so this widens cleanly without a parallel
// expression hierarchy.
//
// Phase 2 lowers each defer site to a per-site `Defer_Block` whose
// `Op` formal points at a synthesised parameterless closure that
// invokes the Call when the block's `Limited_Controlled` Finalize
// fires — Ada finalises in reverse declaration order at scope exit
// *including under exception unwind*, which is exactly Go's LIFO
// defer-during-panic semantics with no defer-chain bookkeeping.
//
// ArgTypes is the Go type of each argument of Call, as *types.Info
// gives it (an entry is nil for a type the IR does not model, and the
// slice is nil without type info). The emitter evaluates the arguments
// into captures of these types when the defer statement runs.
//
// Locals names the variables of the enclosing function's body that the
// deferred call reaches when it runs at exit (a deferred literal's
// captures, or a local bound to a literal used as the callee); its
// arguments are evaluated at the defer statement and do not count. The
// translator guarantees each is declared in the function's top-level
// block; the emitter checks that each is declared in the function's
// declarative region, which is where the deferred call is hoisted to.
type DeferStmt struct {
	Call     Stmt
	ArgTypes []Type
	Locals   []string
}

func (*DeferStmt) irStmt()          {}
func (*DeferStmt) NodeKind() string { return "DeferStmt" }

// FuncLit is a Go function literal that cannot outlive the frame that
// creates it (ADR-0013 decisions 1 and 2): the operand of a `defer`,
// called immediately (`func(){…}()`), or bound once to a local that is
// only ever called. Every other literal escapes and is rejected by the
// translator, so the emitter lowers each FuncLit to a nested Ada
// subprogram that reaches the enclosing variables by up-level access
// (capture by reference).
//
// Name is the subprogram's Go-side name: the local's name for a bound
// literal, else the hidden FuncLitName(n).
type FuncLit struct {
	Name    string
	Params  []*Param
	Results []*Param
	Body    []Stmt
}

func (*FuncLit) irExpr() {}

// NodeKind implements Node.
func (*FuncLit) NodeKind() string { return "FuncLit" }

// funcLitPrefix starts the hidden name of an unbound function literal;
// like initFuncPrefix, `·` keeps it out of the Go identifier space.
const funcLitPrefix = "gada·Lit_"

// FuncLitName is the IR name of the file's n-th unbound function
// literal (1-based, in translation order).
func FuncLitName(n int) string { return fmt.Sprintf("%s%d", funcLitPrefix, n) }

// GoStmt is Go `go f(args)`. Same Call-as-Stmt shape as DeferStmt
// because Go's grammar accepts any call expression after either
// keyword; the divergence is purely emit-side. Phase 3 lowers each
// go-statement to a synthesised parameterless closure passed to
// `Gada.Async.Scheduler.Spawn`. Argument evaluation in Go's spec
// is *eager* — `go f(g())` calls g() in the spawning goroutine,
// then schedules a goroutine that calls f with the captured
// result — but the v1 emit binds a closure over local-named
// arguments, which delivers identical semantics for the closed
// Phase-3 corpus (no nested-call args; the eager-eval lowering
// arrives with Phase 4's compiler-emit work alongside multi-
// return-value handling).
//
// Call is typed as Stmt so it can hold either `*ir.Call` (the
// Phase-3 expected shape) or `*ir.BuiltinCall` (for the
// hypothetical `go panic(x)` and `go recover()` shapes — Go
// rejects both at compile-time, but the IR widens cleanly to
// match DeferStmt's typing without a parallel hierarchy).
type GoStmt struct {
	Call Stmt
}

func (*GoStmt) irStmt()          {}
func (*GoStmt) NodeKind() string { return "GoStmt" }

// ChanSend is Go `c <- v`. Lowers in emit to
// `Channels_Of_<T>.Send (C, V);` where T is the chan element type
// resolved through `c`'s declared type (looked up in
// emit.localTypes). Modelling Send as a *Stmt* — not an Expr — mirrors
// the Go spec: SendStmt is an `ast.Stmt`, never an expression position.
// The IR carries the operand pair separately rather than reusing
// `*ir.Call` because a Call's Fun has no shape that could syntactically
// represent the send arrow without a fictional builtin name; keeping
// the variant explicit also lets emit's Stmt switch reject Send-shaped
// nodes at any later position they appear (defer/go-target lowerings).
type ChanSend struct {
	Chan  Expr
	Value Expr
}

func (*ChanSend) irStmt()          {}
func (*ChanSend) NodeKind() string { return "ChanSend" }

// ChanRecv is Go's `<-c` receive expression. Modelled as an Expr
// (not Stmt) because Go puts `<-c` in expression position — chiefly
// `v := <-c` (single-value form, sub-item d) and `v, ok := <-c`
// (comma-ok form, sub-item e). The two forms differ only in
// CommaOK: false discards the receive's success flag (emit hides
// it in an inner declare scope), true exposes it to a second LHS.
//
// The IR carries CommaOK from the start so sub-items (d) and (e)
// share one Expr variant rather than introducing a second JSON kind
// halfway through. Translate sets it from the surrounding
// AssignStmt context (false for sub-item d's UnaryExpr-ARROW path);
// emit rejects shapes it does not yet support with an explicit
// "comma-ok arrives in sub-item e" message until that lands.
type ChanRecv struct {
	Chan    Expr
	CommaOK bool
}

func (*ChanRecv) irExpr()          {}
func (*ChanRecv) NodeKind() string { return "ChanRecv" }

// TypeAssert is a Go type assertion `x.(T)`. X is the asserted value (an
// interface-typed operand); Type is the asserted type. In the single
// form `v := x.(T)` (CommaOK false) it lowers to an Ada view conversion
// `T (X)`, which raises on a tag mismatch — Go panics; the runtime
// approximation is a raised exception. The comma-ok form
// `v, ok := x.(T)` (CommaOK true) lowers to a membership test plus a
// guarded conversion — item 6b, which both flips this flag in
// transAssign (only ChanRecv is flipped today) and teaches emitVarDecl's
// 2-LHS interceptor to route it. Until then a comma-ok assertion is
// rejected by the generic multi-value-`:=` guard. The type-switch guard
// `x.(type)` is a distinct construct, not this node.
type TypeAssert struct {
	X       Expr
	Type    Type
	CommaOK bool
}

func (*TypeAssert) irExpr()          {}
func (*TypeAssert) NodeKind() string { return "TypeAssert" }

// SelectCaseKind discriminates the three case shapes of a Go
// `select` statement. Timeout_Op (the `<-time.After(d)` shape) is
// deliberately omitted from v1: the Selector runtime exposes it,
// but Phase 3 has no Go-source path to produce one (it requires
// `time.After` from std lib, post-Phase-3). When that path lands,
// it adds a fourth constant here without otherwise reshaping
// SelectCase.
type SelectCaseKind string

const (
	// SelectCaseSend is `case ch <- v: …`. Chan and Value populated;
	// ValueLHS / OKLHS empty; Body holds the case body.
	SelectCaseSend SelectCaseKind = "Send"

	// SelectCaseRecv covers all three Go recv shapes inside a select:
	//   case <-ch:           ValueLHS = "" OKLHS = "" (drain)
	//   case v := <-ch:      ValueLHS = "v" OKLHS = ""
	//   case v, ok := <-ch:  ValueLHS = "v" OKLHS = "ok"
	// Folding "drain" into Recv with empty LHS names (rather than a
	// separate IR variant) keeps emit's per-case dispatch flat — the
	// runtime's Recv_Op handles all three at the Case_Item level via
	// Recv_V_Out / Recv_OK_Out being null when the user discards.
	SelectCaseRecv SelectCaseKind = "Recv"

	// SelectCaseDefault is `default: …`. Only Body populated; Chan,
	// Value, ValueLHS, OKLHS all empty/nil.
	SelectCaseDefault SelectCaseKind = "Default"
)

// SelectCase is one case in a select. Flat record (rather than a
// discriminated union) because the case array is built up by
// generated code one element at a time on the Ada side; a flat
// shape mirrors how `Gada.Async.Selector.Case_Item` is laid out
// and removes one level of pattern-matching from emit.
type SelectCase struct {
	Kind SelectCaseKind

	// Send / Recv: chan operand. Send: also Value to send.
	Chan  Expr
	Value Expr

	// Recv only. Empty strings = unbound (drain or single-value).
	ValueLHS string
	OKLHS    string

	// Case body. Always present (may be empty for `case X:` with
	// no following statements; Go accepts an empty case body).
	Body []Stmt
}

// SelectStmt is Go's `select { case … }` statement. The case list
// preserves source order; emit relies on that to assign 1-based
// Case_Array indices that match the user's `case` ordering. Cases
// is `[]*SelectCase` (not `[]SelectCase`) to match the rest of the
// package's record-typed list-field convention — `File.Decls`,
// `Function.Params`, `MapLit.Entries` are all pointer slices, and
// using value slices here would force a sub-slicing copy whenever
// emit wants to mutate a case in place.
type SelectStmt struct {
	Cases []*SelectCase
}

func (*SelectStmt) irStmt()          {}
func (*SelectStmt) NodeKind() string { return "SelectStmt" }

// TypeSwitch is a Go type switch `switch v := x.(type) { case T: ...;
// default: ... }` (Phase 4 item 6c). X is the class-wide operand being
// switched on; Var is the name bound to the operand *viewed as the
// case's type* inside each typed arm (empty when the switch has no init
// binding, `switch x.(type)`). Cases holds one entry per `case` clause
// in source order; a case with Type == nil is the `default` arm, whose
// Var keeps the operand's own (interface) type.
type TypeSwitch struct {
	X     Expr
	Var   string
	Cases []*TypeSwitchCase
}

func (*TypeSwitch) irStmt()          {}
func (*TypeSwitch) NodeKind() string { return "TypeSwitch" }

// TypeSwitchCase is one arm of a TypeSwitch. Type is the asserted type
// for the arm (nil = default); Body is the arm's statement list.
type TypeSwitchCase struct {
	Type Type
	Body []Stmt
}

// BuiltinCall is a call to a Go predeclared function. Distinguished
// from Call (which carries an arbitrary Fun expression) so the
// emitter can dispatch by name without re-deriving builtin-ness.
//
// Phase 2 names: "append", "len", "cap" (slice item); "delete" (map
// item); "panic", "recover" (defer/panic item). Each later phase
// widens the recognised set.
//
// The node implements both Stmt and Expr because Go allows bare
// `panic(x)` as a statement and `recover()` as an expression in
// `if r := recover(); r != nil`.
type BuiltinCall struct {
	Name string
	Args []Expr
}

func (*BuiltinCall) irExpr()          {}
func (*BuiltinCall) irStmt()          {}
func (*BuiltinCall) NodeKind() string { return "BuiltinCall" }

// Convert is a Go conversion `T(x)` between numeric types: To is T,
// From the operand's type (both from *types.Info). Integer conversions
// truncate or sign-extend and never panic (ADR-0012 decision 4).
type Convert struct {
	X    Expr
	To   Type
	From Type
}

func (*Convert) irExpr() {}

// NodeKind returns the JSON envelope tag for Convert.
func (*Convert) NodeKind() string { return "Convert" }

// Type is the sealed interface for type references. Phase 1 covers
// the four Go basic types the corpus uses; named, struct, slice,
// map, channel, and function types arrive in later phases.
type Type interface {
	irType()
	NodeKind() string
}

// IntType is a Go integer type other than byte/uint8: Kind is "" for
// `int` and otherwise the Go type name ("int8", "int16", "int32" — also
// `rune` —, "int64", "uint", "uint16", "uint32", "uint64", "uintptr").
// Each maps to its own Gada.Core.Ints type (ADR-0012).
type IntType struct {
	Kind string
}

func (*IntType) irType()          {}
func (*IntType) NodeKind() string { return "IntType" }

// StringType is Go `string` (translates to Ada `String`).
type StringType struct{}

func (*StringType) irType()          {}
func (*StringType) NodeKind() string { return "StringType" }

// BoolType is Go `bool` (translates to Ada `Boolean`).
type BoolType struct{}

func (*BoolType) irType()          {}
func (*BoolType) NodeKind() string { return "BoolType" }

// Float64Type is Go `float64` (translates to Ada `Long_Float`).
type Float64Type struct{}

func (*Float64Type) irType()          {}
func (*Float64Type) NodeKind() string { return "Float64Type" }

// ByteType is Go `byte`/`uint8`. As a slice element (`[]byte`) it maps
// to Character inside Gada.Std.Bytes.Byte_Slice (a vector), not to a
// Slices_Of_* instantiation — Gada.Core.Slices' element type must be
// definite and uncontrolled, and String/byte slices use the
// Gada.Std.* vector types instead.
type ByteType struct{}

func (*ByteType) irType() {}

// NodeKind returns the JSON envelope tag for ByteType.
func (*ByteType) NodeKind() string { return "ByteType" }

// ErrorType is Go's predeclared `error` interface. Translates to
// Gada.Std.Errors.Error_Access (nil error = null access).
type ErrorType struct{}

func (*ErrorType) irType() {}

// NodeKind returns the JSON envelope tag for ErrorType.
func (*ErrorType) NodeKind() string { return "ErrorType" }

// AnyType is Go's empty interface (`any`, `interface{}`) as a value
// type: the value recover() returns and panic() takes. Translates to
// Gada.Std.Any_Values.Any_Value (a dynamic type plus a value, or nil).
type AnyType struct{}

func (*AnyType) irType() {}

// NodeKind returns the JSON envelope tag for AnyType.
func (*AnyType) NodeKind() string { return "AnyType" }

// NamedType is a reference to a defined type by name — a struct or
// interface declared elsewhere in the file (`type Point struct {…}`,
// `type Stringer interface {…}`). It appears wherever a Go type is a
// bare identifier that is not a builtin: a parameter or result type
// (`func f(s Stringer)`), and later a struct field or variable type.
// The IR carries only the name; the emitter resolves whether it denotes
// a struct (rendered as the record type) or an interface (rendered as
// the class-wide `Name'Class` view that dispatches) from the file's type
// declarations. A name that resolves to neither is a loud emit error.
type NamedType struct {
	Name string
}

func (*NamedType) irType()          {}
func (*NamedType) NodeKind() string { return "NamedType" }

// SliceType is Go `[]T`. Elem is the element type. Translates to a
// generic instantiation of `Gada.Core.Slices` per element type — the
// emitter tracks one `Slices_Of_<T>` per file.
type SliceType struct {
	Elem Type
}

func (*SliceType) irType()          {}
func (*SliceType) NodeKind() string { return "SliceType" }

// MapType is Go `map[K]V`. Translates to a generic instantiation of
// `Gada.Core.Maps` per (K, V) pair — the emitter tracks one
// `Maps_Of_<K>_To_<V>` per file.
type MapType struct {
	Key   Type
	Value Type
}

func (*MapType) irType()          {}
func (*MapType) NodeKind() string { return "MapType" }

// ChanType is Go `chan T`. Translates to a generic instantiation of
// `Gada.Async.Channels.Bounded` per element type — the emitter
// tracks one `Channels_Of_<T>` per file. Phase 3 emits all chans
// as bidirectional Bounded channels: `make (chan T)` (unbuffered)
// lowers to `Bounded.Make (1)` per the runtime spec's documented
// behavioural approximation, and `make (chan T, N)` to
// `Bounded.Make (N)`. Send-only (`chan<- T`) and receive-only
// (`<-chan T`) directional restrictions are an Ada subtype-of-
// Channel concern — out of scope until the directional types are
// observed in real corpora.
type ChanType struct {
	Elem Type
}

func (*ChanType) irType()          {}
func (*ChanType) NodeKind() string { return "ChanType" }

// PointerType is Go `*T` (Phase 7: used for stdlib pointer types like
// *http.Request, which map to the port's access type). Elem is the
// pointee type.
type PointerType struct {
	Elem Type
}

func (*PointerType) irType()          {}
func (*PointerType) NodeKind() string { return "PointerType" }

// StructField is one named field of a StructType, in source order. A
// Go field group like `X, Y int` expands to one StructField per name.
type StructField struct {
	Name string
	Type Type
}

// StructType is a Go `struct { ... }` type: an ordered list of named
// fields. Anonymous / embedded fields are out of scope for now. Appears
// as the Underlying of a TypeDecl (`type Point struct { ... }`) and,
// recursively, as a field type.
type StructType struct {
	Fields []*StructField
}

func (*StructType) irType()          {}
func (*StructType) NodeKind() string { return "StructType" }

// MethodSig is one method in a method set: a name and a signature, no
// body (an interface declares methods; it does not implement them). It
// is also the shape a concrete type's method exposes for the structural
// satisfaction check (Phase 4 item 4). Params / Results reuse *Param, so
// `func f()`-style unnamed results round-trip as a Param with Name "".
type MethodSig struct {
	Name    string
	Params  []*Param
	Results []*Param
}

// InterfaceType is a Go `interface { ... }` type: the set of method
// signatures a value must provide. The empty `interface{}` (Go's `any`)
// is an InterfaceType with no methods. Embedded interfaces are out of
// scope for now. Appears as the Underlying of a TypeDecl
// (`type Stringer interface { ... }`). Method order follows source.
type InterfaceType struct {
	Methods []*MethodSig
}

func (*InterfaceType) irType()          {}
func (*InterfaceType) NodeKind() string { return "InterfaceType" }

// ---------------------------------------------------------------------------
// JSON marshaling and unmarshaling
//
// Pattern: each concrete node's MarshalJSON serialises an anonymous struct
// whose first field is `"kind":"<NodeName>"` followed by the node's data
// fields. Each interface-typed field is marshaled by the standard library
// (which calls the value's own MarshalJSON), and unmarshaled by reading the
// raw JSON into json.RawMessage and dispatching through unmarshalDecl,
// unmarshalStmt, unmarshalExpr, or unmarshalType.
// ---------------------------------------------------------------------------

func unmarshalDecl(raw json.RawMessage) (Decl, error) {
	var env struct {
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("ir: decoding decl envelope: %w", err)
	}
	switch env.Kind {
	case "Function":
		var n Function
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "TypeDecl":
		var n TypeDecl
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "VarDecl":
		var n VarDecl
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	default:
		return nil, fmt.Errorf("ir: unknown decl kind %q", env.Kind)
	}
}

func unmarshalStmt(raw json.RawMessage) (Stmt, error) {
	var env struct {
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("ir: decoding stmt envelope: %w", err)
	}
	switch env.Kind {
	case "Assign":
		var n Assign
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "If":
		var n If
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "For":
		var n For
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "Return":
		var n Return
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "Call":
		var n Call
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "ExprStmt":
		var n ExprStmt
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "BuiltinCall":
		var n BuiltinCall
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "RangeStmt":
		var n RangeStmt
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "Branch":
		var n Branch
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "DeferStmt":
		var n DeferStmt
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "GoStmt":
		var n GoStmt
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "ChanSend":
		var n ChanSend
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "SelectStmt":
		var n SelectStmt
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "TypeSwitch":
		var n TypeSwitch
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	default:
		return nil, fmt.Errorf("ir: unknown stmt kind %q", env.Kind)
	}
}

func unmarshalExpr(raw json.RawMessage) (Expr, error) {
	var env struct {
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("ir: decoding expr envelope: %w", err)
	}
	switch env.Kind {
	case "Ident":
		var n Ident
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "Lit":
		var n Lit
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "BinOp":
		var n BinOp
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "UnaryOp":
		var n UnaryOp
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "Selector":
		var n Selector
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "MakeChan":
		var n MakeChan
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "MakeSlice":
		var n MakeSlice
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "ChanRecv":
		var n ChanRecv
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "TypeAssert":
		var n TypeAssert
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "SliceLit":
		var n SliceLit
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "IndexExpr":
		var n IndexExpr
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "SliceExpr":
		var n SliceExpr
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "BuiltinCall":
		var n BuiltinCall
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "Convert":
		var n Convert
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "MapLit":
		var n MapLit
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "StructLit":
		var n StructLit
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "Call":
		// Phase 5: stdlib package calls also appear in expression
		// position; the type shares the stmt unmarshal.
		var n Call
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "FuncLit":
		var n FuncLit
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	default:
		return nil, fmt.Errorf("ir: unknown expr kind %q", env.Kind)
	}
}

func unmarshalType(raw json.RawMessage) (Type, error) {
	var env struct {
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("ir: decoding type envelope: %w", err)
	}
	switch env.Kind {
	case "IntType":
		var n struct {
			Kind string `json:"intKind"`
		}
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &IntType{Kind: n.Kind}, nil
	case "StringType":
		return &StringType{}, nil
	case "BoolType":
		return &BoolType{}, nil
	case "Float64Type":
		return &Float64Type{}, nil
	case "ByteType":
		return &ByteType{}, nil
	case "ErrorType":
		return &ErrorType{}, nil
	case "AnyType":
		return &AnyType{}, nil
	case "NamedType":
		var n NamedType
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "SliceType":
		var n SliceType
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "PointerType":
		t := &PointerType{}
		if err := t.UnmarshalJSON(raw); err != nil {
			return nil, err
		}
		return t, nil
	case "ChanType":
		var n ChanType
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "MapType":
		var n MapType
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "StructType":
		var n StructType
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	case "InterfaceType":
		var n InterfaceType
		if err := json.Unmarshal(raw, &n); err != nil {
			return nil, err
		}
		return &n, nil
	default:
		return nil, fmt.Errorf("ir: unknown type kind %q", env.Kind)
	}
}

// unmarshalStmtList preserves the nil-vs-empty distinction so
// round-trips remain reflect.DeepEqual-stable.
// unmarshalNullableTypes decodes a type list whose entries may be JSON
// null (an unknown or not-applicable type).
func unmarshalNullableTypes(raws []json.RawMessage) ([]Type, error) {
	if raws == nil {
		return nil, nil
	}
	out := make([]Type, 0, len(raws))
	for _, r := range raws {
		if string(r) == "null" {
			out = append(out, nil)
			continue
		}
		t, err := unmarshalType(r)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}

func unmarshalStmtList(raws []json.RawMessage) ([]Stmt, error) {
	if raws == nil {
		return nil, nil
	}
	out := make([]Stmt, 0, len(raws))
	for _, r := range raws {
		s, err := unmarshalStmt(r)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

func unmarshalExprList(raws []json.RawMessage) ([]Expr, error) {
	if raws == nil {
		return nil, nil
	}
	out := make([]Expr, 0, len(raws))
	for _, r := range raws {
		e, err := unmarshalExpr(r)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

// unmarshalOptionalStmt handles a single Stmt field that may be JSON
// null (e.g. For.Init / For.Post on a bare `for {}` loop).
func unmarshalOptionalStmt(raw json.RawMessage) (Stmt, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	return unmarshalStmt(raw)
}

func unmarshalOptionalExpr(raw json.RawMessage) (Expr, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	return unmarshalExpr(raw)
}

// --- Package / File / Function / Param ---

func (p *Package) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind  string  `json:"kind"`
		Name  string  `json:"name"`
		Files []*File `json:"files"`
	}{"Package", p.Name, p.Files})
}

func (p *Package) UnmarshalJSON(b []byte) error {
	var aux struct {
		Name  string  `json:"name"`
		Files []*File `json:"files"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	p.Name = aux.Name
	p.Files = aux.Files
	return nil
}

func (f *File) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind    string            `json:"kind"`
		Name    string            `json:"name"`
		Imports []string          `json:"imports"`
		Aliases map[string]string `json:"aliases,omitempty"`
		Decls   []Decl            `json:"decls"`
	}{"File", f.Name, f.Imports, f.Aliases, f.Decls})
}

func (f *File) UnmarshalJSON(b []byte) error {
	var aux struct {
		Name    string            `json:"name"`
		Imports []string          `json:"imports"`
		Aliases map[string]string `json:"aliases"`
		Decls   []json.RawMessage `json:"decls"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	f.Name = aux.Name
	f.Imports = aux.Imports
	f.Aliases = aux.Aliases
	if aux.Decls == nil {
		f.Decls = nil
	} else {
		f.Decls = make([]Decl, 0, len(aux.Decls))
		for _, raw := range aux.Decls {
			d, err := unmarshalDecl(raw)
			if err != nil {
				return err
			}
			f.Decls = append(f.Decls, d)
		}
	}
	return nil
}

func (f *Function) MarshalJSON() ([]byte, error) {
	// Receiver is omitempty: a free function emits no "receiver" key, so
	// the existing function goldens are unchanged and only methods carry
	// the field.
	return json.Marshal(struct {
		Kind     string    `json:"kind"`
		Name     string    `json:"name"`
		Receiver *Receiver `json:"receiver,omitempty"`
		Params   []*Param  `json:"params"`
		Results  []*Param  `json:"results"`
		Body     []Stmt    `json:"body"`
	}{"Function", f.Name, f.Receiver, f.Params, f.Results, f.Body})
}

func (f *Function) UnmarshalJSON(b []byte) error {
	var aux struct {
		Name     string            `json:"name"`
		Receiver *Receiver         `json:"receiver"`
		Params   []*Param          `json:"params"`
		Results  []*Param          `json:"results"`
		Body     []json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	f.Name = aux.Name
	f.Receiver = aux.Receiver
	f.Params = aux.Params
	f.Results = aux.Results
	body, err := unmarshalStmtList(aux.Body)
	if err != nil {
		return err
	}
	f.Body = body
	return nil
}

// MarshalJSON encodes a FuncLit with its "kind" envelope tag.
func (f *FuncLit) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind    string   `json:"kind"`
		Name    string   `json:"name"`
		Params  []*Param `json:"params"`
		Results []*Param `json:"results"`
		Body    []Stmt   `json:"body"`
	}{"FuncLit", f.Name, f.Params, f.Results, f.Body})
}

// UnmarshalJSON decodes a FuncLit, its body through the stmt envelope.
func (f *FuncLit) UnmarshalJSON(b []byte) error {
	var aux struct {
		Name    string            `json:"name"`
		Params  []*Param          `json:"params"`
		Results []*Param          `json:"results"`
		Body    []json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	f.Name = aux.Name
	f.Params = aux.Params
	f.Results = aux.Results
	body, err := unmarshalStmtList(aux.Body)
	if err != nil {
		return err
	}
	f.Body = body
	return nil
}

func (r *Receiver) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind    string `json:"kind"`
		Name    string `json:"name"`
		Type    string `json:"type"`
		Pointer bool   `json:"pointer"`
	}{"Receiver", r.Name, r.Type, r.Pointer})
}

func (r *Receiver) UnmarshalJSON(b []byte) error {
	var aux struct {
		Name    string `json:"name"`
		Type    string `json:"type"`
		Pointer bool   `json:"pointer"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	// Type is the named concrete type a method is attached to; an empty
	// one is malformed IR (the satisfaction check could not place the
	// method). The Name, by contrast, may legitimately be empty —
	// `func (Point) M()` has an unnamed receiver. Guard at this
	// JSON -> IR boundary, like StructField / TypeDecl missing-child.
	if aux.Type == "" {
		return fmt.Errorf("ir: Receiver missing type")
	}
	r.Name = aux.Name
	r.Type = aux.Type
	r.Pointer = aux.Pointer
	return nil
}

func (p *Param) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
		Type Type   `json:"type"`
	}{"Param", p.Name, p.Type})
}

func (p *Param) UnmarshalJSON(b []byte) error {
	var aux struct {
		Name string          `json:"name"`
		Type json.RawMessage `json:"type"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	p.Name = aux.Name
	if len(aux.Type) > 0 && string(aux.Type) != "null" {
		t, err := unmarshalType(aux.Type)
		if err != nil {
			return err
		}
		p.Type = t
	}
	return nil
}

// --- Statements ---

func (a *Assign) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind       string `json:"kind"`
		LHS        []Expr `json:"lhs"`
		Define     bool   `json:"define"`
		RHS        []Expr `json:"rhs"`
		Types      []Type `json:"types,omitempty"`
		Redeclared []bool `json:"redeclared,omitempty"`
	}{"Assign", a.LHS, a.Define, a.RHS, a.Types, a.Redeclared})
}

func (a *Assign) UnmarshalJSON(b []byte) error {
	var aux struct {
		LHS    []json.RawMessage `json:"lhs"`
		Define bool              `json:"define"`
		RHS    []json.RawMessage `json:"rhs"`
		Types  []json.RawMessage `json:"types"`
		Redecl []bool            `json:"redeclared"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	a.Define = aux.Define
	a.Redeclared = aux.Redecl
	types, err := unmarshalNullableTypes(aux.Types)
	if err != nil {
		return err
	}
	a.Types = types
	lhs, err := unmarshalExprList(aux.LHS)
	if err != nil {
		return err
	}
	a.LHS = lhs
	rhs, err := unmarshalExprList(aux.RHS)
	if err != nil {
		return err
	}
	a.RHS = rhs
	return nil
}

func (s *If) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind string `json:"kind"`
		Cond Expr   `json:"cond"`
		Then []Stmt `json:"then"`
		Else []Stmt `json:"else"`
		Init Stmt   `json:"init,omitempty"`
	}{"If", s.Cond, s.Then, s.Else, s.Init})
}

func (s *If) UnmarshalJSON(b []byte) error {
	var aux struct {
		Init json.RawMessage   `json:"init"`
		Cond json.RawMessage   `json:"cond"`
		Then []json.RawMessage `json:"then"`
		Else []json.RawMessage `json:"else"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	init, err := unmarshalOptionalStmt(aux.Init)
	if err != nil {
		return err
	}
	s.Init = init
	cond, err := unmarshalOptionalExpr(aux.Cond)
	if err != nil {
		return err
	}
	s.Cond = cond
	then, err := unmarshalStmtList(aux.Then)
	if err != nil {
		return err
	}
	s.Then = then
	els, err := unmarshalStmtList(aux.Else)
	if err != nil {
		return err
	}
	s.Else = els
	return nil
}

func (s *For) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind string `json:"kind"`
		Init Stmt   `json:"init"`
		Cond Expr   `json:"cond"`
		Post Stmt   `json:"post"`
		Body []Stmt `json:"body"`
	}{"For", s.Init, s.Cond, s.Post, s.Body})
}

func (s *For) UnmarshalJSON(b []byte) error {
	var aux struct {
		Init json.RawMessage   `json:"init"`
		Cond json.RawMessage   `json:"cond"`
		Post json.RawMessage   `json:"post"`
		Body []json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	init, err := unmarshalOptionalStmt(aux.Init)
	if err != nil {
		return err
	}
	s.Init = init
	cond, err := unmarshalOptionalExpr(aux.Cond)
	if err != nil {
		return err
	}
	s.Cond = cond
	post, err := unmarshalOptionalStmt(aux.Post)
	if err != nil {
		return err
	}
	s.Post = post
	body, err := unmarshalStmtList(aux.Body)
	if err != nil {
		return err
	}
	s.Body = body
	return nil
}

func (s *Return) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind    string `json:"kind"`
		Results []Expr `json:"results"`
	}{"Return", s.Results})
}

func (s *Return) UnmarshalJSON(b []byte) error {
	var aux struct {
		Results []json.RawMessage `json:"results"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	results, err := unmarshalExprList(aux.Results)
	if err != nil {
		return err
	}
	s.Results = results
	return nil
}

func (s *Call) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind        string   `json:"kind"`
		Fun         Expr     `json:"fun"`
		Args        []Expr   `json:"args"`
		ResultTypes []Type   `json:"resultTypes,omitempty"`
		ParamTypes  []Type   `json:"paramTypes,omitempty"`
		Lit         *FuncLit `json:"lit,omitempty"`
	}{"Call", s.Fun, s.Args, s.ResultTypes, s.ParamTypes, s.Lit})
}

func (s *Call) UnmarshalJSON(b []byte) error {
	var aux struct {
		Fun         json.RawMessage   `json:"fun"`
		Args        []json.RawMessage `json:"args"`
		ResultTypes []json.RawMessage `json:"resultTypes"`
		ParamTypes  []json.RawMessage `json:"paramTypes"`
		Lit         *FuncLit          `json:"lit"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	s.Lit = aux.Lit
	fun, err := unmarshalOptionalExpr(aux.Fun)
	if err != nil {
		return err
	}
	s.Fun = fun
	args, err := unmarshalExprList(aux.Args)
	if err != nil {
		return err
	}
	s.Args = args
	for _, rt := range aux.ResultTypes {
		t, err := unmarshalType(rt)
		if err != nil {
			return err
		}
		s.ResultTypes = append(s.ResultTypes, t)
	}
	for _, pt := range aux.ParamTypes {
		if string(pt) == "null" {
			s.ParamTypes = append(s.ParamTypes, nil)
			continue
		}
		t, err := unmarshalType(pt)
		if err != nil {
			return err
		}
		s.ParamTypes = append(s.ParamTypes, t)
	}
	return nil
}

func (s *ExprStmt) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind string `json:"kind"`
		X    Expr   `json:"x"`
	}{"ExprStmt", s.X})
}

func (s *ExprStmt) UnmarshalJSON(b []byte) error {
	var aux struct {
		X json.RawMessage `json:"x"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	x, err := unmarshalOptionalExpr(aux.X)
	if err != nil {
		return err
	}
	s.X = x
	return nil
}

// --- Expressions ---

func (e *Ident) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
	}{"Ident", e.Name})
}

func (e *Ident) UnmarshalJSON(b []byte) error {
	var aux struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	e.Name = aux.Name
	return nil
}

func (e *Lit) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind    string  `json:"kind"`
		LitKind LitKind `json:"litKind"`
		Value   string  `json:"value"`
	}{"Lit", e.Kind, e.Value})
}

func (e *Lit) UnmarshalJSON(b []byte) error {
	var aux struct {
		LitKind LitKind `json:"litKind"`
		Value   string  `json:"value"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	e.Kind = aux.LitKind
	e.Value = aux.Value
	return nil
}

func (e *BinOp) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind string `json:"kind"`
		Op   string `json:"op"`
		X    Expr   `json:"x"`
		Y    Expr   `json:"y"`
		Type Type   `json:"type,omitempty"`
	}{"BinOp", e.Op, e.X, e.Y, e.Type})
}

func (e *BinOp) UnmarshalJSON(b []byte) error {
	var aux struct {
		Op   string          `json:"op"`
		X    json.RawMessage `json:"x"`
		Y    json.RawMessage `json:"y"`
		Type json.RawMessage `json:"type"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	e.Op = aux.Op
	if len(aux.Type) > 0 {
		t, err := unmarshalType(aux.Type)
		if err != nil {
			return err
		}
		e.Type = t
	}
	x, err := unmarshalOptionalExpr(aux.X)
	if err != nil {
		return err
	}
	e.X = x
	y, err := unmarshalOptionalExpr(aux.Y)
	if err != nil {
		return err
	}
	e.Y = y
	return nil
}

func (e *UnaryOp) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind string `json:"kind"`
		Op   string `json:"op"`
		X    Expr   `json:"x"`
	}{"UnaryOp", e.Op, e.X})
}

func (e *UnaryOp) UnmarshalJSON(b []byte) error {
	var aux struct {
		Op string          `json:"op"`
		X  json.RawMessage `json:"x"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	e.Op = aux.Op
	x, err := unmarshalOptionalExpr(aux.X)
	if err != nil {
		return err
	}
	e.X = x
	return nil
}

func (e *Selector) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind string `json:"kind"`
		X    Expr   `json:"x"`
		Sel  string `json:"sel"`
	}{"Selector", e.X, e.Sel})
}

func (e *Selector) UnmarshalJSON(b []byte) error {
	var aux struct {
		X   json.RawMessage `json:"x"`
		Sel string          `json:"sel"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	x, err := unmarshalOptionalExpr(aux.X)
	if err != nil {
		return err
	}
	e.X = x
	e.Sel = aux.Sel
	return nil
}

// --- Types ---
//
// The four basic types carry no payload, so their JSON form is just
// `{"kind":"<TypeName>"}`. They have no UnmarshalJSON: the dispatcher
// in unmarshalType constructs them directly.

// MarshalJSON emits IntType; plain `int` keeps the payload-free form.
func (t *IntType) MarshalJSON() ([]byte, error) {
	if t.Kind == "" {
		return []byte(`{"kind":"IntType"}`), nil
	}
	return json.Marshal(struct {
		Kind    string `json:"kind"`
		IntKind string `json:"intKind"`
	}{"IntType", t.Kind})
}

func (*StringType) MarshalJSON() ([]byte, error) {
	return []byte(`{"kind":"StringType"}`), nil
}

func (*BoolType) MarshalJSON() ([]byte, error) {
	return []byte(`{"kind":"BoolType"}`), nil
}

func (*Float64Type) MarshalJSON() ([]byte, error) {
	return []byte(`{"kind":"Float64Type"}`), nil
}

// MarshalJSON emits the payload-free JSON envelope for ByteType.
func (*ByteType) MarshalJSON() ([]byte, error) {
	return []byte(`{"kind":"ByteType"}`), nil
}

// MarshalJSON emits the payload-free JSON envelope for ErrorType.
func (*ErrorType) MarshalJSON() ([]byte, error) {
	return []byte(`{"kind":"ErrorType"}`), nil
}

// MarshalJSON emits the payload-free JSON envelope for AnyType.
func (*AnyType) MarshalJSON() ([]byte, error) {
	return []byte(`{"kind":"AnyType"}`), nil
}

func (t *NamedType) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
	}{"NamedType", t.Name})
}

func (t *NamedType) UnmarshalJSON(b []byte) error {
	var aux struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	if aux.Name == "" {
		return fmt.Errorf("ir: NamedType missing name")
	}
	t.Name = aux.Name
	return nil
}

func (t *SliceType) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind string `json:"kind"`
		Elem Type   `json:"elem"`
	}{"SliceType", t.Elem})
}

func (t *SliceType) UnmarshalJSON(b []byte) error {
	var aux struct {
		Elem json.RawMessage `json:"elem"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	if len(aux.Elem) == 0 || string(aux.Elem) == "null" {
		return fmt.Errorf("ir: SliceType missing elem")
	}
	elem, err := unmarshalType(aux.Elem)
	if err != nil {
		return err
	}
	t.Elem = elem
	return nil
}

func (t *PointerType) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind string `json:"kind"`
		Elem Type   `json:"elem"`
	}{"PointerType", t.Elem})
}

func (t *PointerType) UnmarshalJSON(b []byte) error {
	var aux struct {
		Elem json.RawMessage `json:"elem"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	if len(aux.Elem) == 0 || string(aux.Elem) == "null" {
		return fmt.Errorf("ir: PointerType missing elem")
	}
	elem, err := unmarshalType(aux.Elem)
	if err != nil {
		return err
	}
	t.Elem = elem
	return nil
}

func (t *ChanType) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind string `json:"kind"`
		Elem Type   `json:"elem"`
	}{"ChanType", t.Elem})
}

func (t *ChanType) UnmarshalJSON(b []byte) error {
	var aux struct {
		Elem json.RawMessage `json:"elem"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	if len(aux.Elem) == 0 || string(aux.Elem) == "null" {
		return fmt.Errorf("ir: ChanType missing elem")
	}
	elem, err := unmarshalType(aux.Elem)
	if err != nil {
		return err
	}
	t.Elem = elem
	return nil
}

func (t *StructType) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind   string         `json:"kind"`
		Fields []*StructField `json:"fields"`
	}{"StructType", t.Fields})
}

func (t *StructType) UnmarshalJSON(b []byte) error {
	var aux struct {
		Fields []*StructField `json:"fields"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	t.Fields = aux.Fields
	return nil
}

func (t *InterfaceType) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind    string       `json:"kind"`
		Methods []*MethodSig `json:"methods"`
	}{"InterfaceType", t.Methods})
}

func (t *InterfaceType) UnmarshalJSON(b []byte) error {
	var aux struct {
		Methods []*MethodSig `json:"methods"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	t.Methods = aux.Methods
	return nil
}

func (m *MethodSig) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind    string   `json:"kind"`
		Name    string   `json:"name"`
		Params  []*Param `json:"params"`
		Results []*Param `json:"results"`
	}{"MethodSig", m.Name, m.Params, m.Results})
}

func (m *MethodSig) UnmarshalJSON(b []byte) error {
	var aux struct {
		Name    string   `json:"name"`
		Params  []*Param `json:"params"`
		Results []*Param `json:"results"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	m.Name = aux.Name
	m.Params = aux.Params
	m.Results = aux.Results
	return nil
}

func (s *StructField) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
		Type Type   `json:"type"`
	}{"StructField", s.Name, s.Type})
}

func (s *StructField) UnmarshalJSON(b []byte) error {
	var aux struct {
		Name string          `json:"name"`
		Type json.RawMessage `json:"type"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	s.Name = aux.Name
	if len(aux.Type) == 0 || string(aux.Type) == "null" {
		return fmt.Errorf("ir: StructField %q missing type", aux.Name)
	}
	ft, err := unmarshalType(aux.Type)
	if err != nil {
		return err
	}
	s.Type = ft
	return nil
}

func (d *TypeDecl) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind       string `json:"kind"`
		Name       string `json:"name"`
		Underlying Type   `json:"underlying"`
	}{"TypeDecl", d.Name, d.Underlying})
}

func (d *TypeDecl) UnmarshalJSON(b []byte) error {
	var aux struct {
		Name       string          `json:"name"`
		Underlying json.RawMessage `json:"underlying"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	d.Name = aux.Name
	if len(aux.Underlying) == 0 || string(aux.Underlying) == "null" {
		return fmt.Errorf("ir: TypeDecl %q missing underlying", aux.Name)
	}
	u, err := unmarshalType(aux.Underlying)
	if err != nil {
		return err
	}
	d.Underlying = u
	return nil
}

// MarshalJSON encodes a VarDecl with its "VarDecl" kind tag.
func (d *VarDecl) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind  string `json:"kind"`
		Name  string `json:"name"`
		Type  Type   `json:"type"`
		Value Expr   `json:"value,omitempty"`
	}{"VarDecl", d.Name, d.Type, d.Value})
}

// UnmarshalJSON decodes a VarDecl; the type is required.
func (d *VarDecl) UnmarshalJSON(b []byte) error {
	var aux struct {
		Name  string          `json:"name"`
		Type  json.RawMessage `json:"type"`
		Value json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	d.Name = aux.Name
	if len(aux.Type) == 0 || string(aux.Type) == "null" {
		return fmt.Errorf("ir: VarDecl %q missing type", aux.Name)
	}
	t, err := unmarshalType(aux.Type)
	if err != nil {
		return err
	}
	d.Type = t
	v, err := unmarshalOptionalExpr(aux.Value)
	if err != nil {
		return err
	}
	d.Value = v
	return nil
}

// --- Slice / Index / Builtin expressions ---

func (e *SliceLit) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind  string `json:"kind"`
		Elem  Type   `json:"elem"`
		Elems []Expr `json:"elems"`
	}{"SliceLit", e.Elem, e.Elems})
}

func (e *SliceLit) UnmarshalJSON(b []byte) error {
	var aux struct {
		Elem  json.RawMessage   `json:"elem"`
		Elems []json.RawMessage `json:"elems"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	if len(aux.Elem) == 0 || string(aux.Elem) == "null" {
		return fmt.Errorf("ir: SliceLit missing elem")
	}
	elem, err := unmarshalType(aux.Elem)
	if err != nil {
		return err
	}
	e.Elem = elem
	elems, err := unmarshalExprList(aux.Elems)
	if err != nil {
		return err
	}
	e.Elems = elems
	return nil
}

func (e *MakeChan) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind     string `json:"kind"`
		Elem     Type   `json:"elem"`
		Capacity Expr   `json:"capacity,omitempty"`
	}{"MakeChan", e.Elem, e.Capacity})
}

// MarshalJSON emits the tagged envelope for MakeSlice.
func (e *MakeSlice) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind string `json:"kind"`
		Elem Type   `json:"elem"`
		Len  Expr   `json:"len,omitempty"`
	}{"MakeSlice", e.Elem, e.Len})
}

// UnmarshalJSON parses the tagged envelope for MakeSlice.
func (e *MakeSlice) UnmarshalJSON(b []byte) error {
	var aux struct {
		Elem json.RawMessage `json:"elem"`
		Len  json.RawMessage `json:"len,omitempty"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	if len(aux.Elem) == 0 || string(aux.Elem) == "null" {
		return fmt.Errorf("ir: MakeSlice missing elem")
	}
	elem, err := unmarshalType(aux.Elem)
	if err != nil {
		return err
	}
	e.Elem = elem
	if len(aux.Len) != 0 && string(aux.Len) != "null" {
		ln, err := unmarshalExpr(aux.Len)
		if err != nil {
			return err
		}
		e.Len = ln
	}
	return nil
}

func (e *MakeChan) UnmarshalJSON(b []byte) error {
	var aux struct {
		Elem     json.RawMessage `json:"elem"`
		Capacity json.RawMessage `json:"capacity,omitempty"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	if len(aux.Elem) == 0 || string(aux.Elem) == "null" {
		return fmt.Errorf("ir: MakeChan missing elem")
	}
	elem, err := unmarshalType(aux.Elem)
	if err != nil {
		return err
	}
	e.Elem = elem
	if len(aux.Capacity) != 0 && string(aux.Capacity) != "null" {
		capacity, err := unmarshalExpr(aux.Capacity)
		if err != nil {
			return err
		}
		e.Capacity = capacity
	}
	return nil
}

func (e *IndexExpr) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind  string `json:"kind"`
		X     Expr   `json:"x"`
		Index Expr   `json:"index"`
	}{"IndexExpr", e.X, e.Index})
}

func (e *IndexExpr) UnmarshalJSON(b []byte) error {
	var aux struct {
		X     json.RawMessage `json:"x"`
		Index json.RawMessage `json:"index"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	x, err := unmarshalOptionalExpr(aux.X)
	if err != nil {
		return err
	}
	e.X = x
	idx, err := unmarshalOptionalExpr(aux.Index)
	if err != nil {
		return err
	}
	e.Index = idx
	return nil
}

func (e *SliceExpr) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind string `json:"kind"`
		X    Expr   `json:"x"`
		Low  Expr   `json:"low"`
		High Expr   `json:"high"`
	}{"SliceExpr", e.X, e.Low, e.High})
}

func (e *SliceExpr) UnmarshalJSON(b []byte) error {
	var aux struct {
		X    json.RawMessage `json:"x"`
		Low  json.RawMessage `json:"low"`
		High json.RawMessage `json:"high"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	x, err := unmarshalOptionalExpr(aux.X)
	if err != nil {
		return err
	}
	e.X = x
	lo, err := unmarshalOptionalExpr(aux.Low)
	if err != nil {
		return err
	}
	e.Low = lo
	hi, err := unmarshalOptionalExpr(aux.High)
	if err != nil {
		return err
	}
	e.High = hi
	return nil
}

func (e *BuiltinCall) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
		Args []Expr `json:"args"`
	}{"BuiltinCall", e.Name, e.Args})
}

func (e *BuiltinCall) UnmarshalJSON(b []byte) error {
	var aux struct {
		Name string            `json:"name"`
		Args []json.RawMessage `json:"args"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	e.Name = aux.Name
	args, err := unmarshalExprList(aux.Args)
	if err != nil {
		return err
	}
	e.Args = args
	return nil
}

// --- Map type / literal / range statement ---

func (t *MapType) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind  string `json:"kind"`
		Key   Type   `json:"key"`
		Value Type   `json:"value"`
	}{"MapType", t.Key, t.Value})
}

func (t *MapType) UnmarshalJSON(b []byte) error {
	var aux struct {
		Key   json.RawMessage `json:"key"`
		Value json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	if len(aux.Key) == 0 || string(aux.Key) == "null" {
		return fmt.Errorf("ir: MapType missing key")
	}
	if len(aux.Value) == 0 || string(aux.Value) == "null" {
		return fmt.Errorf("ir: MapType missing value")
	}
	k, err := unmarshalType(aux.Key)
	if err != nil {
		return err
	}
	t.Key = k
	v, err := unmarshalType(aux.Value)
	if err != nil {
		return err
	}
	t.Value = v
	return nil
}

func (e *MapEntry) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind  string `json:"kind"`
		Key   Expr   `json:"key"`
		Value Expr   `json:"value"`
	}{"MapEntry", e.Key, e.Value})
}

func (e *MapEntry) UnmarshalJSON(b []byte) error {
	var aux struct {
		Key   json.RawMessage `json:"key"`
		Value json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	k, err := unmarshalOptionalExpr(aux.Key)
	if err != nil {
		return err
	}
	e.Key = k
	v, err := unmarshalOptionalExpr(aux.Value)
	if err != nil {
		return err
	}
	e.Value = v
	return nil
}

func (e *MapLit) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind    string      `json:"kind"`
		Key     Type        `json:"key"`
		Value   Type        `json:"value"`
		Entries []*MapEntry `json:"entries"`
	}{"MapLit", e.Key, e.Value, e.Entries})
}

func (e *MapLit) UnmarshalJSON(b []byte) error {
	var aux struct {
		Key     json.RawMessage `json:"key"`
		Value   json.RawMessage `json:"value"`
		Entries []*MapEntry     `json:"entries"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	if len(aux.Key) == 0 || string(aux.Key) == "null" {
		return fmt.Errorf("ir: MapLit missing key")
	}
	if len(aux.Value) == 0 || string(aux.Value) == "null" {
		return fmt.Errorf("ir: MapLit missing value")
	}
	k, err := unmarshalType(aux.Key)
	if err != nil {
		return err
	}
	e.Key = k
	v, err := unmarshalType(aux.Value)
	if err != nil {
		return err
	}
	e.Value = v
	e.Entries = aux.Entries
	return nil
}

func (e *StructLitField) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind  string `json:"kind"`
		Name  string `json:"name,omitempty"`
		Value Expr   `json:"value"`
	}{"StructLitField", e.Name, e.Value})
}

func (e *StructLitField) UnmarshalJSON(b []byte) error {
	var aux struct {
		Name  string          `json:"name"`
		Value json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	e.Name = aux.Name
	// A struct-literal field always carries a value — unlike a MapEntry,
	// where a nil key/value is a documented shape. Require it at the
	// JSON -> IR boundary so malformed IR fails here with a targeted
	// message rather than later as a generic `emit: unsupported expr
	// <nil>`.
	if len(aux.Value) == 0 || string(aux.Value) == "null" {
		return fmt.Errorf("ir: StructLitField missing value")
	}
	v, err := unmarshalExpr(aux.Value)
	if err != nil {
		return err
	}
	e.Value = v
	return nil
}

func (e *StructLit) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind     string            `json:"kind"`
		TypeName string            `json:"typeName"`
		Fields   []*StructLitField `json:"fields"`
	}{"StructLit", e.TypeName, e.Fields})
}

func (e *StructLit) UnmarshalJSON(b []byte) error {
	var aux struct {
		TypeName string            `json:"typeName"`
		Fields   []*StructLitField `json:"fields"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	if aux.TypeName == "" {
		return fmt.Errorf("ir: StructLit missing typeName")
	}
	e.TypeName = aux.TypeName
	e.Fields = aux.Fields
	return nil
}

func (s *RangeStmt) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind      string `json:"kind"`
		KeyName   string `json:"keyName"`
		ValueName string `json:"valueName"`
		Define    bool   `json:"define"`
		X         Expr   `json:"x"`
		XType     Type   `json:"xType,omitempty"`
		Body      []Stmt `json:"body"`
	}{"RangeStmt", s.KeyName, s.ValueName, s.Define, s.X, s.XType, s.Body})
}

func (s *RangeStmt) UnmarshalJSON(b []byte) error {
	var aux struct {
		KeyName   string            `json:"keyName"`
		ValueName string            `json:"valueName"`
		Define    bool              `json:"define"`
		X         json.RawMessage   `json:"x"`
		XType     json.RawMessage   `json:"xType"`
		Body      []json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	if len(aux.XType) != 0 && string(aux.XType) != "null" {
		t, err := unmarshalType(aux.XType)
		if err != nil {
			return err
		}
		s.XType = t
	}
	s.KeyName = aux.KeyName
	s.ValueName = aux.ValueName
	s.Define = aux.Define
	x, err := unmarshalOptionalExpr(aux.X)
	if err != nil {
		return err
	}
	s.X = x
	body, err := unmarshalStmtList(aux.Body)
	if err != nil {
		return err
	}
	s.Body = body
	return nil
}

// MarshalJSON encodes a Branch with its kind envelope.
func (s *Branch) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind  string `json:"kind"`
		Tok   string `json:"tok"`
		Label string `json:"label,omitempty"`
	}{"Branch", s.Tok, s.Label})
}

// UnmarshalJSON decodes a Branch, rejecting a tok other than break or
// continue.
func (s *Branch) UnmarshalJSON(b []byte) error {
	var aux struct {
		Tok   string `json:"tok"`
		Label string `json:"label"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	if aux.Tok != "break" && aux.Tok != "continue" {
		return fmt.Errorf("ir: Branch tok %q is not break or continue", aux.Tok)
	}
	s.Tok, s.Label = aux.Tok, aux.Label
	return nil
}

func (s *DeferStmt) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind     string   `json:"kind"`
		Call     Stmt     `json:"call"`
		ArgTypes []Type   `json:"argTypes,omitempty"`
		Locals   []string `json:"locals,omitempty"`
	}{"DeferStmt", s.Call, s.ArgTypes, s.Locals})
}

func (s *DeferStmt) UnmarshalJSON(b []byte) error {
	var aux struct {
		Call     json.RawMessage   `json:"call"`
		ArgTypes []json.RawMessage `json:"argTypes"`
		Locals   []string          `json:"locals"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	s.Locals = aux.Locals
	if len(aux.Call) == 0 || string(aux.Call) == "null" {
		return fmt.Errorf("ir: DeferStmt missing call")
	}
	c, err := unmarshalStmt(aux.Call)
	if err != nil {
		return err
	}
	s.Call = c
	for _, raw := range aux.ArgTypes {
		if string(raw) == "null" {
			s.ArgTypes = append(s.ArgTypes, nil)
			continue
		}
		t, err := unmarshalType(raw)
		if err != nil {
			return err
		}
		s.ArgTypes = append(s.ArgTypes, t)
	}
	return nil
}

func (s *GoStmt) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind string `json:"kind"`
		Call Stmt   `json:"call"`
	}{"GoStmt", s.Call})
}

func (s *GoStmt) UnmarshalJSON(b []byte) error {
	var aux struct {
		Call json.RawMessage `json:"call"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	if len(aux.Call) == 0 || string(aux.Call) == "null" {
		return fmt.Errorf("ir: GoStmt missing call")
	}
	c, err := unmarshalStmt(aux.Call)
	if err != nil {
		return err
	}
	s.Call = c
	return nil
}

func (s *ChanSend) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind  string `json:"kind"`
		Chan  Expr   `json:"chan"`
		Value Expr   `json:"value"`
	}{"ChanSend", s.Chan, s.Value})
}

func (s *ChanSend) UnmarshalJSON(b []byte) error {
	var aux struct {
		Chan  json.RawMessage `json:"chan"`
		Value json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	if len(aux.Chan) == 0 || string(aux.Chan) == "null" {
		return fmt.Errorf("ir: ChanSend missing chan")
	}
	if len(aux.Value) == 0 || string(aux.Value) == "null" {
		return fmt.Errorf("ir: ChanSend missing value")
	}
	c, err := unmarshalExpr(aux.Chan)
	if err != nil {
		return err
	}
	v, err := unmarshalExpr(aux.Value)
	if err != nil {
		return err
	}
	s.Chan = c
	s.Value = v
	return nil
}

func (e *ChanRecv) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind    string `json:"kind"`
		Chan    Expr   `json:"chan"`
		CommaOK bool   `json:"commaOk"`
	}{"ChanRecv", e.Chan, e.CommaOK})
}

func (e *ChanRecv) UnmarshalJSON(b []byte) error {
	var aux struct {
		Chan    json.RawMessage `json:"chan"`
		CommaOK bool            `json:"commaOk"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	if len(aux.Chan) == 0 || string(aux.Chan) == "null" {
		return fmt.Errorf("ir: ChanRecv missing chan")
	}
	c, err := unmarshalExpr(aux.Chan)
	if err != nil {
		return err
	}
	e.Chan = c
	e.CommaOK = aux.CommaOK
	return nil
}

func (e *TypeAssert) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind    string `json:"kind"`
		X       Expr   `json:"x"`
		Type    Type   `json:"type"`
		CommaOK bool   `json:"commaOk"`
	}{"TypeAssert", e.X, e.Type, e.CommaOK})
}

func (e *TypeAssert) UnmarshalJSON(b []byte) error {
	var aux struct {
		X       json.RawMessage `json:"x"`
		Type    json.RawMessage `json:"type"`
		CommaOK bool            `json:"commaOk"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	if len(aux.X) == 0 || string(aux.X) == "null" {
		return fmt.Errorf("ir: TypeAssert missing x")
	}
	if len(aux.Type) == 0 || string(aux.Type) == "null" {
		return fmt.Errorf("ir: TypeAssert missing type")
	}
	x, err := unmarshalExpr(aux.X)
	if err != nil {
		return err
	}
	t, err := unmarshalType(aux.Type)
	if err != nil {
		return err
	}
	e.X = x
	e.Type = t
	e.CommaOK = aux.CommaOK
	return nil
}

// SelectCase Marshal/Unmarshal. Chan and Value are optional (only
// populated for Send / Recv); Body is always present (potentially
// an empty list for `case X:` with no body statements). Kind is
// the load-bearing discriminator; missing-Kind unmarshal fails
// loudly so a regression doesn't silently default to Default.
// Pointer receiver matches the rest of the package's MarshalJSON
// impls — value receivers would copy the embedded interface fields
// at every encode.
func (sc *SelectCase) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind     SelectCaseKind `json:"kind"`
		Chan     Expr           `json:"chan,omitempty"`
		Value    Expr           `json:"value,omitempty"`
		ValueLHS string         `json:"valueLhs,omitempty"`
		OKLHS    string         `json:"okLhs,omitempty"`
		Body     []Stmt         `json:"body"`
	}{sc.Kind, sc.Chan, sc.Value, sc.ValueLHS, sc.OKLHS, sc.Body})
}

func (sc *SelectCase) UnmarshalJSON(b []byte) error {
	var aux struct {
		Kind     SelectCaseKind    `json:"kind"`
		Chan     json.RawMessage   `json:"chan"`
		Value    json.RawMessage   `json:"value"`
		ValueLHS string            `json:"valueLhs"`
		OKLHS    string            `json:"okLhs"`
		Body     []json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	if aux.Kind == "" {
		return fmt.Errorf("ir: SelectCase missing kind")
	}
	switch aux.Kind {
	case SelectCaseSend, SelectCaseRecv, SelectCaseDefault:
		// ok
	default:
		return fmt.Errorf("ir: SelectCase unknown kind %q", aux.Kind)
	}
	sc.Kind = aux.Kind
	sc.ValueLHS = aux.ValueLHS
	sc.OKLHS = aux.OKLHS
	c, err := unmarshalOptionalExpr(aux.Chan)
	if err != nil {
		return err
	}
	sc.Chan = c
	v, err := unmarshalOptionalExpr(aux.Value)
	if err != nil {
		return err
	}
	sc.Value = v
	body, err := unmarshalStmtList(aux.Body)
	if err != nil {
		return err
	}
	sc.Body = body
	return nil
}

func (s *TypeSwitch) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind  string            `json:"kind"`
		X     Expr              `json:"x"`
		Var   string            `json:"var"`
		Cases []*TypeSwitchCase `json:"cases"`
	}{"TypeSwitch", s.X, s.Var, s.Cases})
}

func (s *TypeSwitch) UnmarshalJSON(b []byte) error {
	var aux struct {
		X     json.RawMessage   `json:"x"`
		Var   string            `json:"var"`
		Cases []json.RawMessage `json:"cases"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	if len(aux.X) == 0 || string(aux.X) == "null" {
		return fmt.Errorf("ir: TypeSwitch missing x")
	}
	x, err := unmarshalExpr(aux.X)
	if err != nil {
		return err
	}
	s.X = x
	s.Var = aux.Var
	if aux.Cases == nil {
		s.Cases = nil
		return nil
	}
	cases := make([]*TypeSwitchCase, 0, len(aux.Cases))
	for i, raw := range aux.Cases {
		c := &TypeSwitchCase{}
		if err := c.UnmarshalJSON(raw); err != nil {
			return fmt.Errorf("ir: TypeSwitch.Cases[%d]: %w", i, err)
		}
		cases = append(cases, c)
	}
	s.Cases = cases
	return nil
}

func (c *TypeSwitchCase) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Type Type   `json:"type"`
		Body []Stmt `json:"body"`
	}{c.Type, c.Body})
}

func (c *TypeSwitchCase) UnmarshalJSON(b []byte) error {
	var aux struct {
		Type json.RawMessage   `json:"type"`
		Body []json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	// A nil Type marks the default arm; it must round-trip as nil.
	if len(aux.Type) == 0 || string(aux.Type) == "null" {
		c.Type = nil
	} else {
		t, err := unmarshalType(aux.Type)
		if err != nil {
			return err
		}
		c.Type = t
	}
	body, err := unmarshalStmtList(aux.Body)
	if err != nil {
		return err
	}
	c.Body = body
	return nil
}

func (s *SelectStmt) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind  string        `json:"kind"`
		Cases []*SelectCase `json:"cases"`
	}{"SelectStmt", s.Cases})
}

func (s *SelectStmt) UnmarshalJSON(b []byte) error {
	var aux struct {
		Cases []json.RawMessage `json:"cases"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	// Preserve nil-vs-empty distinction per the package docstring:
	// a missing or null "cases" field round-trips back to nil, not
	// to an empty slice. Without this guard, `make(..., 0, 0)`
	// would silently promote a nil source to an empty slice and
	// reflect.DeepEqual would fail across round-trips of select
	// fixtures whose Cases happen to be nil during construction.
	if aux.Cases == nil {
		s.Cases = nil
		return nil
	}
	cases := make([]*SelectCase, 0, len(aux.Cases))
	for i, raw := range aux.Cases {
		sc := &SelectCase{}
		if err := sc.UnmarshalJSON(raw); err != nil {
			return fmt.Errorf("ir: SelectStmt.Cases[%d]: %w", i, err)
		}
		cases = append(cases, sc)
	}
	s.Cases = cases
	return nil
}

// MarshalJSON emits a Convert with its operand and both types.
func (e *Convert) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Kind string `json:"kind"`
		X    Expr   `json:"x"`
		To   Type   `json:"to"`
		From Type   `json:"from"`
	}{"Convert", e.X, e.To, e.From})
}

// UnmarshalJSON decodes a Convert; x and to are required.
func (e *Convert) UnmarshalJSON(b []byte) error {
	var aux struct {
		X    json.RawMessage `json:"x"`
		To   json.RawMessage `json:"to"`
		From json.RawMessage `json:"from"`
	}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}
	if len(aux.X) == 0 || string(aux.X) == "null" ||
		len(aux.To) == 0 || string(aux.To) == "null" {
		return fmt.Errorf("ir: Convert missing x or to")
	}
	x, err := unmarshalExpr(aux.X)
	if err != nil {
		return err
	}
	to, err := unmarshalType(aux.To)
	if err != nil {
		return err
	}
	e.X, e.To = x, to
	if len(aux.From) > 0 && string(aux.From) != "null" {
		from, err := unmarshalType(aux.From)
		if err != nil {
			return err
		}
		e.From = from
	}
	return nil
}
