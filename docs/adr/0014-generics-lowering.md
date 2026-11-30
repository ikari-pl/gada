---
type: adr
title: "ADR-0014: Go generics lower by compiler-side monomorphization"
status: proposed
created: 2026-11-30
deciders: [ikari]
tags: [compiler, generics, lowering, spark, emit]
related:
  - "[[0001-go-frontend-via-go-ast]]"
  - "[[0002-runtime-layered]]"
  - "[[0008-spark-policy]]"
  - "[[roadmap/09-language-completeness]]"
---

# ADR-0014: Go generics lower by compiler-side monomorphization

> **Status: proposed — owner approval pending.** The Decision section
> is written in the present tense per [[0000-record-architecture-decisions]],
> but nothing here is implemented and nothing is settled until the owner
> accepts it. The three options are laid out in full so that picking a
> different one needs no further research.

## Context

[[roadmap/09-language-completeness]] item *"Generics: type parameters on
functions and types"* requires generic functions and types with `any`,
`comparable`, union and method constraints to match Go, and requires
this ADR to record the lowering first. Today the probe
`tests/conformance/lang_generics` (`func Max[T int | float64]`) fails
in the emitter with `type "T" is not a struct or interface`, and
`transReceiver` rejects `Point[T]` receivers.

Facts about the codebase that constrain the choice:

- **The emitter dispatches on static, concrete types.** `[]int` becomes
  `Slices_Of_Integer.Slice` from a per-unit
  `package Slices_Of_Integer is new Gada.Core.Slices (...)`; maps,
  channels and selectors follow the same `<Pkg>_Of_<T>` scheme
  (`elemBaseName`, `mapPairKey`, `slicePkgFor` in
  `compiler/internal/emit/emit.go`). Zero values, `fmt` routing, string
  handling (`String` vs `Unbounded_String`) and operator choice are all
  decided from the concrete IR type at emit time.
- **The translator is mostly syntactic.** `transType` maps `ast.Expr`
  to `ir.Type`; `*types.Info` is used for call result types
  (`goOneToIR`) and is always present on the driver path
  (`compiler/cmd/gada/build.go` loads with `NeedTypesInfo`).
- **Runtime generics are Ada generics with definite private formals**
  (`Gada.Core.Slices`: `type Element_Type is private`; `Gada.Core.Maps`:
  `Key_Type`, `Value_Type`, `Hash`, `"="`, `Default_Value`).
- **Go guarantees a finite, statically known instance set.** There are
  no generic methods in interfaces and no polymorphic recursion:
  `go/types` rejects `func F[T any](x T) { F[[]T](nil) }` and
  `type T[P any] struct{ next *T[[]P] }` with `instantiation cycle`
  (measured, V1 below). `types.Info.Instances` records every
  instantiation, including inferred ones.

Forces in tension: fidelity to Go semantics inside generic bodies;
SPARK/Ravenscar friendliness of the emitted code (project default:
prefer it even at small ergonomic cost); idiomatic Ada 2022 output and
natural Ada-side interop (Pure Goal 3); code size; and the cost of the
change in a 5.8 kLOC emitter built around concrete types.

### Options

The running example:

```go
func Map[T, U any](s []T, f func(T) U) []U { ... }
func Max[T int | float64](a, b T) T { if a > b { return a }; return b }
type Stack[T any] struct{ items []T }
func (s *Stack[T]) Push(x T) { s.items = append(s.items, x) }
```

**Option A — one Ada generic unit per Go generic, instantiated per
type-argument set.** The Ada compiler monomorphizes.

```ada
generic
   type T is private;
   type U is private;
   with package Slices_Of_T is new Gada.Core.Slices (Element_Type => T, others => <>);
   with package Slices_Of_U is new Gada.Core.Slices (Element_Type => U, others => <>);
function Map_G
  (S : Slices_Of_T.Slice;
   F : not null access function (X : T) return U) return Slices_Of_U.Slice;

generic
   type T is private;
   with function ">" (L, R : T) return Boolean is <>;
function Max_G (A, B : T) return T;

function Map_Of_Integer_Long_Float is new Map_G
  (T => Integer, U => Long_Float,
   Slices_Of_T => Slices_Of_Integer, Slices_Of_U => Slices_Of_Long_Float);
function Max_Of_Integer is new Max_G (Integer);
```

**Option B — compiler-side monomorphization (stenciling).** The
translator walks the `go/types` instance set and emits one ordinary,
non-generic Ada declaration per instance. No Ada `generic` appears for
user code.

```ada
function Map_Of_Integer_Long_Float
  (S : Slices_Of_Integer.Slice;
   F : not null access function (X : Integer) return Long_Float)
   return Slices_Of_Long_Float.Slice;

function Max_Of_Integer (A, B : Integer) return Integer;
function Max_Of_Long_Float (A, B : Long_Float) return Long_Float;

type Stack_Of_Integer is record
   Items : Slices_Of_Integer.Slice := Slices_Of_Integer.Empty;
end record;
procedure Push (S : in out Stack_Of_Integer; X : Integer);
```

**Option C — dictionary passing.** One shared body per Go generic;
type-parameter values travel in a uniform erased form and operations
come from a per-type dictionary passed as a hidden argument.

```ada
type Less_Fn is access function (L, R : System.Address) return Boolean;
type Copy_Fn is access procedure (Dst, Src : System.Address);
type Dictionary is record
   Size : Natural;
   Less : Less_Fn;
   Copy : Copy_Fn;
   --  ... Zero, Equal, Hash, To_Any, one slot per operator and method used
end record;

procedure Max_Shared (Dict : Dictionary; A, B, Result : System.Address);
--  call site: Max_Shared (Dict_Integer, A'Address, B'Address, R'Address);
```

(Function-typed parameters are sketched as anonymous access types; the
real shape follows the closure-representation ADR of the same phase and
is the same under A and B.)

## Decision

1. **User-written Go generics lower by compiler-side monomorphization
   (Option B).** For every instance in the transitive closure of
   `types.Info.Instances`, the translator produces an ordinary
   `ir.Function` / `ir.TypeDecl` with the type parameters substituted
   by concrete types. The emitter sees no type parameters and emits no
   Ada `generic` for user code.
2. **The instance set is a worklist closure.** Seeds are instances
   whose type arguments contain no type parameters. Translating an
   instance body under its substitution environment yields further
   instances (`Wrap[T]` inside `Pair[int]` becomes `Wrap[int]`), which
   are enqueued. Instances are deduplicated by generic origin plus
   `types.Identical` type arguments. Termination is guaranteed by the
   `go/types` instantiation-cycle check.
3. **Instance names follow the existing `<Name>_Of_<Args>` scheme**
   (`Max_Of_Integer`, `Stack_Of_Integer`,
   `Map_Of_Integer_Long_Float`), using the same Ada base names as
   `Slices_Of_<T>`. Collisions are resolved with a stable numeric
   suffix. Reflect metadata keeps the Go name (`main.Stack[int]`).
4. **Emission order within a unit is: incomplete instance types, full
   instance types in dependency order, runtime-generic instantiations,
   subprogram specs for every function and method instance, then
   bodies.** Specs-before-bodies makes mutual recursion between
   instances legal in both layouts (`Main`'s declarative part and
   `Main_Types`).
5. **Constraints emit nothing.** `go/types` has already checked them.
   Inside an instance, `any` is the concrete type, `comparable`'s `==`
   is that type's equality, union-constrained operators and untyped
   constants resolve exactly as in non-generic code, and a
   method-constraint call `x.String()` is a direct call to the concrete
   method. Constraint interfaces with type sets are never emitted as
   Ada types.
6. **A generic type instance is an ordinary Ada type; all of its
   methods are emitted for each instance** (the method set must be
   complete for interface satisfaction and reflection).
7. **Hand-written runtime ports of generic stdlib APIs remain Ada
   generics, instantiated once per type-argument set per program.**
   `sync.OnceValue[T]`, `atomic.Pointer[T]`, `slices.*`, `maps.*` are
   Ada generic units in `Gada.Std` whose formals are chosen by the
   human author; the compiler instantiates them through the same
   mechanism as `Slices_Of_<T>`. Generic stdlib functions over slices
   and maps take the caller's instantiation as a formal package
   (`with package S is new Gada.Core.Slices (<>)`), never their own.
8. **Generics require `*types.Info`.** Parser-only translation (corpus
   fixtures) rejects type parameters with a named diagnostic.

## Consequences

- **What now becomes easier.**
  - *Go semantics hold by construction.* An instance body goes through
    the same translate and emit paths as hand-written non-generic
    code, so every existing type-directed decision (slice/map package
    selection, zero values, string representation, `fmt` verbs, the
    integer overflow lowering chosen by its own ADR) applies unchanged.
    There is no second semantics to keep in sync.
  - *SPARK and Ravenscar.* Instances are plain Ada: no generics, no
    access-to-subprogram, no `System.Address`. Whether an instance is
    in SPARK depends only on its concrete body, so `gada build
    -mode=spark` needs no generics-specific rules. GNATprove analyses
    generic instances, not templates, so Option A would not have
    bought proof reuse. (Stated from GNATprove's documented behaviour;
    `gnatprove` is not installed on the host used for this ADR.)
  - *Recursive and mutually recursive generics.* `type List[T] struct
    { next *List[T] }` and `Even[T]`/`Odd[T]` are ordinary recursive
    declarations after substitution (V6).
  - *Implementation locality.* The change is concentrated in
    `translate`: a substitution environment consulted by `transType`
    and `goOneToIR`, `transReceiver` accepting `Name[T]`, and call
    sites renamed via `info.Instances`. The IR gains at most an origin
    field for diagnostics and reflect names. The emitter gains the
    spec-before-body ordering and nothing type-parameter-shaped.
  - *Performance.* Static calls, unboxed values, full inlining; the
    same code GNAT would generate for a hand-specialized function.
- **What now becomes harder.**
  - *Code size grows with the number of instances.* This is the same
    growth GNAT's own generic expansion has (V7: each instance is a
    separate symbol), so only Option C would avoid it.
  - *Ada callers get only the instances the Go program asked for.* An
    Ada unit cannot instantiate a transpiled Go generic at a new type.
    A Go-side forcing declaration (`var _ = Max[int32]`) is the
    workaround; it is recorded in `Info.Instances` like any other use.
  - *Translation time and diagnostics multiply.* A body is translated
    once per instance; an unsupported construct in a generic body must
    be reported once per source position, not once per instance.
  - *Emitted source is larger and further from the Go source* than an
    Ada generic would be.
  - *Multi-package placement is open.* An instance needs visibility of
    the generic's package internals and of the type arguments'
    packages. Programs are single-package today, so instances live in
    `Main` / `Main_Types`; the multi-package phase must decide the
    unit (a child of the defining package is the obvious candidate)
    before generics cross package boundaries.
- **What is now off-limits.**
  - The emitter does not grow a "type parameter" IR type. A PR that
    teaches emit paths about opaque formal types is rejected unless it
    supersedes this ADR.
  - No dictionary passing, boxing of type-parameter values, or
    `System.Address` erasure for generics.
  - User-code generics are not emitted as Ada `generic` units. An
    Ada-facing generic façade for exported Go generics (Pure Goal 3)
    is a legitimate future extension, but it arrives as its own ADR
    and must answer V2–V5 below.
  - A runtime generic is not instantiated twice for the same type
    arguments in one program; duplicate instantiations produce
    incompatible types (V2).

## Alternatives considered

**Option A — Ada generic per Go generic.** Its strengths are real: it
is the idiomatic Ada 2022 shape, each Go declaration is translated
once, the emitted source mirrors the Go source, and an Ada program
could instantiate a transpiled generic at its own types. It is also
what the roadmap item's wording anticipated. It loses on fidelity and
cost, for reasons that were each checked against GNAT 15:

- *Type identity leaks into every signature* (V2, V3). A generic that
  instantiates `Gada.Core.Slices (T)` itself gets a `[]T` that is a
  different Ada type from the caller's `Slices_Of_Integer.Slice`. Every
  composite over a type parameter that appears in a signature, or
  escapes through `any`, must therefore be a formal package supplied
  by the caller. The formal list is mechanical but large, and it makes
  the Ada-side instantiation far less "natural" than the option's
  headline suggests.
- *Mutual recursion between generic functions is illegal* (V4): GNAT
  reports `circular instantiation`. The lowering would have to detect
  recursion groups and merge them into one generic package.
- *Predefined operators re-emerge* (V5). With an integer-category
  formal (`type T is range <>`), `+` inside the generic is the
  predefined operator even when the actual type overrides it. If the
  overflow ADR lands on user-defined wrapping operators, generic bodies
  would silently trap where Go wraps. Avoiding this means `is private`
  plus a formal subprogram per operator used.
- *Mixed unions have no formal category* (V5). `int | float64` must be
  `is private`, and then `x + 1` does not compile: a private formal has
  no literals. Every untyped constant needs a formal conversion.
- *Definite formals exclude `String`* (V5): `Max[string]` is rejected
  until Go strings have a definite representation everywhere.
- *The emitter must learn opaque types* in every type-directed path
  listed in Context. That is the bulk of the 5.8 kLOC file.

Option A is retained where a human writes the Ada (Decision 7) and
those problems are solved once, by hand, per runtime unit.

**Option C — dictionary passing.** Smallest code, one body per
generic, and the only option that scales to an unbounded instance set
— which Go does not have. It loses clearly: values of type-parameter
type need a uniform erased representation, which Ada does not provide,
so the shared body works on `System.Address` plus sizes (V8 compiles
and runs, but only with `System.Address_To_Access_Conversions`). That
is outside SPARK, defeats the typed `Gada.Core.Slices` / `Maps` /
`Channels` generics (a second, untyped runtime would be needed for
`[]T`, `map[K]V`, `chan T`), turns every `+` and `==` into an indirect
call, and needs thunks wherever a `func(T) U` crosses the boundary. It
is the least SPARK-friendly and the most expensive to build.

**GC-shape stenciling with dictionaries (what `gc` does).** One body
per memory shape plus a dictionary for the rest. It combines the
implementation cost of B and C to save code size and compile time,
neither of which is a GADA goal (see Non-goals: performance parity).
Not pursued; a measured code-size problem would reopen it.

## Validation

Measured on the project toolchain (GNAT 15.0.1 from
`gnat_native_15.1.2`, `-gnat2022`; Go 1.27.4). Sources were throwaway
probes and are not committed.

- **V1 — the instance set is finite and visible.** A `go/types` probe
  printed `Info.Instances`: inferred calls are recorded (`Pair` →
  `[int]`, `[string]`); instantiations inside a generic body carry
  type-parameter arguments (`Wrap` → `[T]`, `[[]T]`), which is why
  Decision 2 needs a closure rather than a flat read; and both
  `F[[]T]` inside `F[T]` and `*T[[]P]` inside `T[P]` are rejected with
  `instantiation cycle`. Go 1.27.4 also accepts a method with its own
  type parameters (`func (S) M[T any](x T) T`) and records it the same
  way; `compiler/go.mod` is at `go 1.22.0`, so this is out of scope
  until the language version is raised, and needs no design change.
- **V2 — duplicate instantiations are incompatible.** A generic that
  instantiated `Gada.Core.Slices (T)` internally, called with the
  caller's `Slices_Of_Integer.Slice`: `expected private type
  "Slices_Of_T.Slice" ... found private type "Slices_Of_Integer.Slice"`.
- **V3 — Option A is feasible with formal packages.** The `Map_G`
  sketch above, against the real `runtime/src/gada-core-slices`,
  compiled, linked with libgc and printed `1.5` for
  `Map([]int{1,2,3}, half)[2]`. This is also the shape Decision 7
  prescribes for `Gada.Std` generic functions.
- **V4 — mutual recursion.** `Even_G` and `Odd_G` each instantiating
  the other: `circular instantiation: "Even_G" instantiated in "Odd_G"`.
- **V5 — operators, literals, definiteness.** With a `range -128 ..
  127` type whose `"+"` is overridden to wrap, `127 + 1` gave `-128`
  directly and through `type T is private; with function "+" ... is
  <>`, but raised `Constraint_Error` through `type T is range <>`.
  `X + 1` with `T is private`: `invalid operand types for operator "+"
  ... right operand has type universal integer`. Instantiating a
  private formal with `String`: `actual for "T" must be a definite
  subtype`.
- **V6 — Option B shape.** Incomplete type, access type, full record,
  specs, then bodies for `List_Of_Integer`, `Even_Of_Integer`,
  `Odd_Of_Integer` nested in a procedure compiled with `-gnatwa`
  without warnings and ran correctly.
- **V7 — code size.** Two instantiations of `Max_G` in one unit
  produced two separate function symbols at `-O2`: GNAT expands each
  instance and does not share bodies, so A and B have the same
  per-instance cost.
- **V8 — Option C shape.** The `Dictionary` / `Max_Shared` sketch
  compiled and returned the right value, using address-to-access
  conversions on both sides of every operation.

Not validated: any `gnatprove` run (tool not installed on this host),
and multi-package programs (not yet supported by the compiler).
