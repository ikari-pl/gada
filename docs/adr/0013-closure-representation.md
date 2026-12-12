---
type: adr
title: "ADR-0013: Escaping closures are GC-allocated tagged objects; non-escaping literals stay nested subprograms"
status: accepted
created: 2026-11-30
deciders: [ikari]
tags: [compiler, closures, defer, goroutines, gc, spark, ravenscar]
related:
  - "[[0003-gc-boehm-for-v1]]"
  - "[[0004-scheduler-libco-for-v1]]"
  - "[[0006-runtime-performance-bar]]"
  - "[[0008-spark-policy]]"
  - "[[0009-ravenscar-conditional-spark]]"
  - "[[0011-go-main-return-exit]]"
  - "[[roadmap/09-language-completeness]]"
  - "[[roadmap/11-verification-spark]]"
---

# ADR-0013: Escaping closures are GC-allocated tagged objects; non-escaping literals stay nested subprograms

> **Status: accepted (2026-11-30, owner).** The owner's answers to
> the open questions are recorded in *Owner decisions* at the end; they
> amend decision 8 (captured controlled values are rejected, not
> leaked). Implementation is the Phase 9 closures item.

## Context

[[roadmap/09-language-completeness]] item "ADR + function literals and
closures" requires this record before any code. Go function literals
capture variables **by reference**, may **escape** the frame that
created them (returned, stored, handed to `go`), and carry two idioms
the roadmap names explicitly: `defer func(){ if r := recover(); r != nil {…} }()`
and `go func(){…}()`. Go 1.22 (the conformance module's `go` directive)
additionally makes `for` loop variables **per-iteration**.

What exists today:

- The translator has no function-literal or function-type node; a
  literal is rejected (`translate: unsupported expr *ast.FuncLit`).
- `defer f(x)` and `go f()` already lower to *nested Ada procedures*
  (`Defer_Closure_<n>`, `Go_Closure_<n>`) taken with GNAT's
  `'Unrestricted_Access` (`compiler/internal/emit/emit.go`,
  `emitDeferClosure`, `emitGoClosure`). `go f(x, y)` uses a per-site
  `Go_Closure_<n>` record on the Ada heap, moved through
  `Scheduler.Spawn (Body_Proc, Closure : System.Address)` with two
  `Unchecked_Conversion`s and an `Unchecked_Deallocation`.
- `package main` is emitted as `procedure Main` with every user
  function nested inside it; other packages are `package body P`.
- GC memory is reached only through `Gada.Core.Memory.Allocate`
  (slices, maps). There is no GC storage pool, so no Ada access type
  allocates from the collector.

Facts measured for this ADR (GNAT 15.1.2, libgc 8.2.12, macOS arm64;
method in *Evidence* below), each of which constrains the design:

1. **libgc does not see the Ada heap or Ada task stacks.** 2000
   GC-allocated records referenced only from an Ada `new` block were
   all collected; 2000 referenced only from the stack of a blocked,
   unregistered Ada task were all collected. `Goroutine_Record`, libco
   cothread stacks, channel ring buffers and `Ada.Containers` are all
   Ada-heap (malloc) storage; scheduler workers are unregistered Ada
   tasks. This is the open imperfection "Goroutine-stack registration
   with libgc is not wired", and it means a GC-allocated environment
   held only by a goroutine is freed under it.
2. **Today's `defer` is not registered at the statement.** One
   `Defer_Block` per *site* is declared at function entry, so a `defer`
   placed after an early `return` runs anyway, and arguments are read
   at exit rather than at the `defer`. Both were reproduced with
   `gada build` against `go run` (GADA printed an extra "deferred ran";
   `x := 1; defer show(x); x = 2` printed 2, Go prints 1). A `defer`
   inside a loop would run once. Closures make these visible, because
   deferred literals routinely sit behind conditions and capture state.
3. **Ada accessibility rules bite the emitted shape.** An allocator for
   a closure type declared inside a procedure, targeting a library-level
   class-wide access type, is rejected ("type in allocator has deeper
   level than designated class-wide type"). Literal types therefore
   cannot live inside `procedure Main`.

Forces in tension: Go semantics (aliasing, escape, unbounded lifetime)
want heap environments and a collector; the project default is the more
Ravenscar/SPARK-friendly choice, and SPARK forbids exactly that
aliasing; [[0006-runtime-performance-bar]] promises zero-allocation
`defer`.

## Options

Running example:

```go
func counter() func() int {
    n := 0
    return func() int { n++; return n }
}
```

### Option A — fat pair: (code access, environment address)

```ada
type Func_Ret_Integer_Code is
  access function (Env : System.Address) return Integer;
type Func_Ret_Integer is record              --  Go: func() int
   Code : Func_Ret_Integer_Code;
   Env  : System.Address := System.Null_Address;
end record;

type Counter_Env_1 is record
   N : not null Integer_Cell;
end record;
type Counter_Env_1_Ref is access Counter_Env_1
  with Storage_Pool => Gada.Core.Memory.Pool;
function To_Env  is new Ada.Unchecked_Conversion (System.Address, Counter_Env_1_Ref);
function To_Addr is new Ada.Unchecked_Conversion (Counter_Env_1_Ref, System.Address);

function Counter_Lit_1 (Env : System.Address) return Integer is
   N : Integer renames To_Env (Env).N.all;
begin
   N := @ + 1;
   return N;
end Counter_Lit_1;

function Counter return Func_Ret_Integer is
   N_Cell : constant not null Integer_Cell := new Integer'(0);
begin
   return (Code => Counter_Lit_1'Access,
           Env  => To_Addr (new Counter_Env_1'(N => N_Cell)));
end Counter;
--  call site:  C.Code (C.Env)
```

Compiles and runs (prints 2 on the second call). It is the classic
closure-conversion shape and what `go f(x, y)` already does. Costs: the
environment is type-erased, so every lifted body starts with an
`Unchecked_Conversion` from `System.Address`; a func value is two words,
so assignment is not atomic and a racing reader can pair one closure's
code with another's environment; `nil` is a convention on `Code`.

### Option B — closure objects: one tagged type per literal

```ada
--  once per Go func signature
package Func_Ret_Integer is                  --  Go: func() int
   type Func is interface;
   function Call (Self : Func) return Integer is abstract;
   type Ref is access Func'Class
     with Storage_Pool => Gada.Core.Memory.Pool;
end Func_Ret_Integer;

--  once per function literal, at library level
package Counter_Lit_1 is
   type Closure is new Func_Ret_Integer.Func with record
      N : not null Integer_Cell;             --  captured by reference
   end record;
   overriding function Call (Self : Closure) return Integer;
end Counter_Lit_1;

package body Counter_Lit_1 is
   overriding function Call (Self : Closure) return Integer is
      N : Integer renames Self.N.all;        --  body emits `N` unchanged
   begin
      N := @ + 1;
      return N;
   end Call;
end Counter_Lit_1;

function Counter return Func_Ret_Integer.Ref is
   N_Cell : constant not null Integer_Cell := new Integer'(0);
   N : Integer renames N_Cell.all;           --  rest of Counter emits `N`
begin
   return new Counter_Lit_1.Closure'(N => N_Cell);
end Counter;
--  call site:  C.Call        nil test:  C = null
```

Compiles and runs with the output Go produces (`2`, then `0 1 2` for
three closures over a per-iteration loop variable, with a forced
collection in between, then `TRUE` for the nil test). This is Go's own
representation — a func value is one pointer to a closure object —
with the Ada tag standing where Go keeps the code pointer. No
`System.Address`, no unchecked conversion, captured variables are typed
components, `nil` is `null`, a nil call raises `Constraint_Error` (a Go
runtime error per [[0011-go-main-return-exit]]). Costs: a call is a
dispatching call (two loads and an indirect call instead of one);
primitives must be declared in a package spec, so each literal needs
its own nested package; all of it must be at library level (fact 3).

### Option C — nested Ada subprograms (downward closures only)

```ada
--  Go: n := 0; inc := func() { n++ }; inc(); inc(); fmt.Println(n)
procedure Main is
   N : Integer := 0;
   procedure Inc is
   begin
      N := @ + 1;                            --  up-level access = capture by reference
   end Inc;
begin
   Inc;
   Inc;
   Put_Line (N'Image);                       --   2
end Main;
```

Zero allocation, no access types, no GC, legal SPARK (the sketch
compiles under `SPARK_Mode => On` with a `Global` contract), and
exactly what `Defer_Closure_<n>` already is. It is **only correct while
the enclosing frame is live**: a nested subprogram cannot be returned,
stored or handed to a goroutine. Used alone it would need whole-program
escape analysis and still could not express `counter` above.

### Option D — defunctionalisation / generic instantiation

Turn every func-typed parameter into a generic formal subprogram, or
every func value into an enumeration plus a dispatcher `case`. No
indirect calls and SPARK-friendly, but it needs the whole program at
once, cannot type a func stored in a struct, map or channel without
the closed-world enumeration, and breaks the separate compilation that
Pure Goal 3 (Ada code `with`-ing a transpiled package) depends on.

## Decision

1. **We use two lowerings, chosen syntactically per literal.** A
   literal that provably cannot outlive its frame lowers to a nested
   subprogram (Option C); every other literal lowers to a closure
   object (Option B). There is no fat-pair form.

2. **A literal is non-escaping exactly when** it is (a) the operand of
   a `defer`, (b) called immediately (`func(){…}()`), or (c) bound once
   to a local that is used only in call position and is not itself
   referenced from an escaping literal. Everything else — returned,
   assigned to anything else, stored, passed as an argument, sent, the
   operand of `go` — escapes. The test reads `go/types` uses only; it
   never inspects callees.

3. **A Go func type is an interface type plus a class-wide access
   type**, declared once per signature (`Func_Ret_Integer.Func` /
   `.Ref` above); a func value is a `Ref`. The runtime declares the
   signatures it consumes itself, starting with `func()` as
   `Gada.Core.Funcs.Thunk` / `Thunk_Ref`. `nil` is `null`; func values
   compare only against `nil`, as in Go. A named function or method
   value used as a func value gets a capture-free closure type whose
   `Call` forwards.

4. **Capture is by reference through GC cells.** A variable captured by
   an escaping literal is allocated in a cell at its declaration and
   named through a `renames` of the dereference, in the enclosing
   function and in the closure body alike, so every other emission
   path keeps writing the plain identifier. A captured variable that
   is never assigned after initialisation may be captured by value
   instead (not observable; an optimisation, not a second semantics).

5. **Loop variables are per-iteration (Go 1.22).** When a three-clause
   `for` variable is captured by an escaping literal, each iteration
   gets a fresh cell, initialised from the previous one *before* the
   post statement runs, as the Go spec prescribes. `range` variables
   are declared inside the loop body. Loops whose variables are not
   captured are emitted as before.

6. **`go` takes a closure object.** `go func(){…}()` and `go f(x, y)`
   both build a `Thunk` at the `go` statement — arguments evaluated
   there into components — and call
   `Gada.Async.Scheduler.Spawn (F : not null Gada.Core.Funcs.Thunk_Ref)`.
   The per-site `Go_Closure_<n>` record, its two unchecked conversions
   and its `Unchecked_Deallocation` are removed.

7. **`defer` registers at the statement.** A deferred literal lowers to
   a nested procedure behind the existing `Defer_Block`, armed by a
   per-site flag set where the `defer` executes, with call arguments
   snapshotted there. If any `defer` in a function sits inside a loop
   (or behind a backward `goto`), all of that function's defers instead
   push closure objects onto one per-call `Gada.Core.Defer` frame that
   runs them LIFO at exit. `recover()` inside a deferred literal is the
   existing `Panic.Recover`; the per-function wrapper returns the named
   results as they stand, so a deferred literal that assigns `err`
   changes what the caller sees.

8. **Everything that can hold a closure or a cell is GC-visible, and
   this is a precondition, not a follow-up.** Closure objects and cells
   allocate from a storage pool over `Gada.Core.Memory`. Before
   escaping closures ship: scheduler workers register with the
   collector, cothread stacks are collector-scanned, and a spawned
   goroutine's pending `Thunk_Ref` lives in scanned storage. Cell and
   closure access types carry `pragma No_Heap_Finalization`. An
   escaping literal that would capture a variable whose type is not
   GC-native (today's `Unbounded_String` strings, vector-backed
   `[]string`) is **rejected at compile time** rather than leaked; see
   *Owner decisions*, 4.

9. **`package main` is emitted as a library-level package** with a
   one-line main procedure, so that literal types and their bodies are
   library-level and can see the program's other functions.

10. **Modes.** `-mode=spark` accepts only non-escaping literals of
    forms (b) and (c), which are plain nested subprograms with no
    access type; an escaping literal is a diagnostic naming the line.
    Ravenscar-profile hosted builds accept closures unchanged (no
    tasking construct is involved; allocation is explicit and from the
    GC pool). A target built without the collector accepts only
    non-escaping literals.

## Consequences

- **What now becomes easier.**
  - The two idioms the roadmap names need no heap at all:
    `defer func(){ recover() }()` is a nested procedure (built against
    the real runtime: `safeDiv(6,3)` → `2 0`, `safeDiv(1,0)` → `0 7`,
    as Go), keeping [[0006-runtime-performance-bar]]'s zero-allocation
    defer for every function without a `defer` in a loop.
  - Emitted Ada for closures has no `System.Address`, no
    `Unchecked_Conversion` and no `'Unrestricted_Access`; `go f(x, y)`
    loses all three as well. An Ada caller of a transpiled package can
    implement a Go func type by deriving from the interface (Pure
    Goal 3).
  - A func value is one word, so it is assigned atomically and can sit
    in any slot that holds a pointer.
  - Decision 7 fixes the two measured `defer` deviations for named
    functions too, with regression cases.
  - The `renames` scheme means capture analysis changes declarations,
    not the expression/statement emitter.

- **What now becomes harder.**
  - The collector-root work in decision 8 is real runtime work in
    `Gada.Async` (thread registration, cothread stacks, and telling
    libgc the live stack on each context switch). It is done; see
    *Collector roots* below. It also retired an existing hazard for
    slices and maps used inside goroutines.
  - Restructuring `package main` (decision 9) touches every `main`
    golden file.
  - Two lowerings mean two code paths and a classifier to keep sound;
    its conservative direction (when in doubt, escape) costs
    allocations, never correctness.
  - Each escaping literal costs one GC allocation per creation plus one
    per mutated captured variable, and each call is a dispatch. Under
    a conservative collector a retained closure retains its cells.
  - Until strings and string slices are GC-native, escaping literals
    cannot capture them (compile-time rejection, logged in
    `docs/imperfections.md`). No leak is shipped.
  - `chan func()` (and a channel of any struct holding a func) stays
    rejected until channel ring buffers are GC-visible; they are
    Ada-heap arrays today. Slices and maps of funcs are fine: their
    backing store already comes from `Gada.Core.Memory.Allocate`.
  - Func type identity across separately emitted packages needs one
    declaration per signature per program; the same question is
    already open for slice, map and channel instantiations.
  - `Gada.Std` callback parameters (`Char_Predicate`, `Handler_Func`,
    …) are named access-to-subprogram types and cannot take a
    capturing literal; they migrate to the interface types in
    [[roadmap/10-stdlib-completion]].

- **What is now off-limits.**
  - No fat-pointer `(code, environment address)` func values, and no
    new `System.Address` environment punning in emitted code. A PR
    adding either is rejected unless it supersedes this ADR.
  - No `'Unrestricted_Access` to a nested subprogram that can outlive
    its frame. The only sanctioned use is `Defer_Block`, whose
    finalisation is bounded by the declaring block.
  - No reference-counted or manually freed environments; closure and
    cell lifetime belongs to the collector ([[0003-gc-boehm-for-v1]]).
  - No escaping closures in `-mode=spark`, and no "SPARK-mode closure
    object" variant: shared mutable capture is aliasing that SPARK's
    ownership rules exclude by construction.
  - Shipping escaping closures before decision 8's preconditions hold.
    That would be silent breakage that appears only when a collection
    happens to run.

## Alternatives considered

- **Option A alone (fat pair).** Closest to the existing `go f(x, y)`
  code and cheapest to bolt on, with a direct rather than dispatching
  call. It lost on type safety (an address-punned environment in every
  body), on the two-word value (non-atomic assignment, awkward `nil`,
  awkward storage in maps and channels), and on house preference: it
  spreads `System.Address` and unchecked conversions through generated
  code that Option B keeps free of both. It needs the same GC-root work
  and the same library-level lifting, so it saves little.

- **Option B alone (every literal a closure object).** One code path
  and no classifier. It lost because it would allocate for
  `defer func(){…}()` and for local helper literals, abandoning the
  zero-allocation defer of [[0006-runtime-performance-bar]]; because it
  would leave `-mode=spark` and collector-less targets with no closures
  at all; and because it would make the roadmap's most common idiom
  wait on the collector-root work.

- **Option C alone (nested subprograms everywhere).** The most
  SPARK- and Ravenscar-friendly form and the project default where it
  applies — which is why it is kept for every literal that qualifies.
  Alone it cannot represent a returned or stored closure or
  `go func(){…}()`, all of which the roadmap item requires.

- **Option D (defunctionalisation or generics).** Rejected: it needs a
  closed world, which contradicts separate compilation and Ada/Go
  interop.

- **One shared environment record per function instead of per-variable
  cells.** Fewer allocations when several variables are captured, but
  every closure retains every captured variable of the frame, and
  per-iteration loop variables would need a fresh copy of the whole
  record each iteration. Cells match what `gc` does ("moved to heap")
  and make decision 5 a one-line allocation.

- **A real escape analysis (interprocedural, or via known non-retaining
  callees such as `sort.Slice`).** More literals would avoid the heap.
  Deferred: the syntactic rule already covers `defer`, immediate calls
  and local helpers; the rest can be added later without changing
  either representation.

## Evidence

All on GNAT 15.1.2 (`-gnat2022`), libgc 8.2.12, macOS arm64,
2026-11-30. Sketches were stand-alone programs using a storage pool
whose `Allocate` calls `GC_malloc`.

| Claim | Result |
|---|---|
| Option A sketch compiles and runs | prints `2`, nil test `TRUE` |
| Option B sketch compiles and runs, including Go 1.22 loop cells and a forced collection | prints `2`, `0`, `1`, `2`, `TRUE` |
| Option C sketch compiles under `SPARK_Mode => On` | prints `2` (`gnatprove` is not installed; legality checked by the compiler only, nothing proved) |
| Deferred literal with `recover()` and a named result, as a nested procedure behind the real `Gada.Core.Defer` / `Gada.Core.Panic` | `2 0` and `0 7`, matching Go |
| Closure type declared inside a procedure | rejected: "type in allocator has deeper level than designated class-wide type" |
| GC records referenced only from an Ada-heap block | 2000 of 2000 collected |
| … only from a blocked, unregistered Ada task's stack | 2000 of 2000 collected |
| … same task after `GC_allow_register_threads` + `GC_register_my_thread` | 0 of 2000 collected |
| … only from a `GC_malloc_uncollectable` block | 0 of 2000 collected |
| … only from a GC block held by a library-level variable | 0 of 2000 collected |
| First allocation racing between two tasks before `GC_init` | libgc aborts ("Exclusion ranges overlap"); the collector must be initialised before workers start |
| Controlled objects allocated through the GC pool | default: all 1000 finalised when the access type goes away; with `pragma No_Heap_Finalization` (library-level access types only): 0 |
| `defer` after an early `return` (`gada build` vs `go run`) | GADA runs the deferred call anyway |
| `x := 1; defer show(x); x = 2` | GADA prints 2, Go prints 1 |

Not validated when this ADR was accepted: the libgc protocol for a
goroutine running on a cothread stack, anything on Linux, and any SPARK
proof. The first two are settled in the next section; no SPARK proof has
been run.

## Collector roots (decision 8, implemented and amended 2026-12-02)

The C layer is `runtime/src/gada_core_memory_roots.c`, reached through
`Gada.Core.Memory` and its children `Stacks` and `Pools`.

- **Threads.** `Memory.Initialize` runs `GC_init` and
  `GC_allow_register_threads` once, from `Scheduler.Init` on the main
  task. Each worker registers itself (`GC_get_stack_base`,
  `GC_register_my_thread`) and a controlled guard unregisters it.
- **The running stack.** libgc scans a registered thread from its stack
  pointer to its recorded stack bottom (`GC_push_all_stacks`,
  `GC_stack_range_for`). A `GC_set_sp_corrector` hook sees each thread's
  stopped stack pointer. When it lies in a coroutine stack, the hook has
  libgc scan the thread's own stack from where it was left, and the root
  hook pushes the coroutine stack from that pointer.
- **Parked stacks**, including a worker's own stack while it runs a
  goroutine, are pushed from the saved stack pointer to the cold end by
  a `GC_set_push_other_roots` hook (`gc_mark.h`), which then calls the
  previous hook, as that interface requires.
- **No atomicity needed.** A collection may stop a thread anywhere in a
  switch, because the live stack is found from the stopped stack pointer,
  not from the bookkeeping. Before the pointer changes, the stack being
  left already has its saved pointer and the thread names both stacks.
  Freeing a stack clears a thread's reference to it. The first version of
  this change missed that, and the next collection crashed on Linux.
- **Registers.** libco saves registers in an area that is not scanned,
  so the switch first spills the callee-saved ones to the stack
  (`__builtin_unwind_init`). That frame must stay live: the first
  version made a tail call, which popped it, and lost pointers held only
  in registers. `Context_Suite` has a regression test.
- **Pending goroutines.** Goroutine records and the emitted `go f(x)`
  argument records are allocated from `Pools.Scanned`: `malloc` blocks on
  a list that the same hook pushes, freed explicitly. The first version
  used `GC_malloc_uncollectable`. That call can start a collection, and
  libgc aborts when the allocating thread is not registered, so `Spawn`
  from a plain Ada task could end the process.
- **Secondary stacks.** GNAT puts results of caller-unknown size on a
  per-task secondary stack. Each goroutine now has its own
  (`Memory.Stacks`), because goroutines that interleave on one worker
  overwrote each other's `String` temporaries. The hook scans them all,
  including the threads' own and the chunks GNAT adds from the heap. It
  reads `System.Secondary_Stack`'s private layout. GNAT 14.2 (x86-64
  Linux) and 15.1 (aarch64 macOS) agree on it, and a fresh stack is
  checked against it, so a different toolchain stops the program.

Rejected: *uncollectable memory for the stacks* scans all 256 KiB of every
goroutine and still leaves the thread's recorded bottom wrong;
*`GC_add_roots` per stack* has the same cost and libgc limits the number
of root sets; *the allocator lock across every switch* (the version first
shipped, with `GC_set_stackbottom`) made all workers wait for each other.

*`GC_set_sp_corrector`* was first rejected here because `gc.h` calls it
crude and some targets lack it. It is used after all: the sources of
8.2.6 and 8.2.12 compile it in on every hosted target (amd64 and arm64,
Linux and macOS), it was enough to drop the lock, and
`gada_gc_initialize` stops the program where libgc lacks it.

Cost: on macOS arm64 a yield takes about 110 ns with one worker and 100 ns
of wall time per yield with eight, against 196 and 537 before there were
collector roots and 279 and 958 with the lock. `runtime/PERF.md`,
"Collector-aware context switch", has the tables.

## Open questions for the owner

1. **Accept the two-lowering split**, or prefer one code path (Option B
   everywhere) at the cost of allocating defers and no closures in
   `-mode=spark`?
2. **Order of work.** Recommended: non-escaping literals and the
   `defer` fix first (they need no collector work and unblock
   `lang_closure_capture` and `lang_defer_recover_closure`), then the
   collector roots, then closure objects (`lang_closure_escape`,
   `lang_go_closure`). The alternative is to hold the whole item until
   the roots land.
3. **`package main` as a library-level package** (decision 9) — agreed,
   or keep `procedure Main` and declare closure types in a sibling
   generated package?
4. **Interim for controlled captures.** Accept the documented leak, or
   reject capturing `string` / `[]string` variables in escaping
   literals until they are GC-native?
5. **`recover()` reached through a helper.** Go returns `nil` unless
   `recover` is called directly by the deferred function; GADA's
   `Recover` does not check. Left to the `panic(any)` / `recover()`
   item unless the owner wants it settled here.

If accepted, the roadmap item decomposes into sub-items along
question 2's order, each with its own conformance cases; that
decomposition is a separate roadmap commit.

## Owner decisions (2026-11-30)

1. **Two lowerings.** Accepted, and it is the only correct shape:
   non-escaping literals are nested subprograms, escaping ones are
   GC-allocated closure objects.
2. **Order of work.** Accepted: non-escaping literals and the `defer`
   fixes first, then collector roots, then closure objects.
3. **`package main` as a library-level package.** Accepted.
4. **Controlled captures are rejected, not leaked, and the rejection
   lifts itself.** The compiler has exactly one predicate,
   "is this type GC-native?", derived from the same type-representation
   table the emitter uses to choose a type's Ada representation. It is not a
   separate allow-list. An escaping capture of a non-GC-native type is
   rejected with a diagnostic naming the type and linking the
   imperfections entry. When the string / string-slice representation
   becomes GC-native, that table changes, the predicate becomes true,
   and the same programs compile with no closure-side edit. The
   conformance case that captures a `string` in an escaping literal is
   listed in `tests/conformance/KNOWN_FAILURES` (`lang:closure_string_capture`)
   so the ratchet forces its removal, and proves it runs correctly,
   the moment it starts passing.
5. **`recover()` through a helper.** Left to the `panic(any)` /
   `recover()` item.
