# Phase 9 — Go language completeness (the stdlib's missing prerequisites)

[← Phase 8](08-stdlib-wave4-crypto.md) · [Index](README.md) · Next: [Phase 10 →](10-stdlib-completion.md)

**Status:** `IN_PROGRESS` (opened 2026-11-30)
**Prerequisites:** [Phase 8](08-stdlib-wave4-crypto.md) `DONE`
**Goal:** Lift the compiler restrictions that make ordinary Go — and
most of the already-written `Gada.Std.*` runtime — unreachable from Go
source. Every restriction whose diagnostic still says "not supported in
Phase N" / "await Phase N" for an N that is `DONE` is a debt this phase
pays.

**Why this phase exists (audit, 2026-11-30).** Phases 1–4 shipped with
explicit deferrals ("Phase 1 supports only…", "string fields ride a
later item", "direct method calls ride a later item") whose *later
item was never written*. Phases 5–8 then measured stdlib work with Ada
AUnit suites and one hand-shaped example each, so nothing caught that
idiomatic Go could not reach the ports. An end-to-end probe run
(`gada build` + diff against `go run`) found that `n++`, `x += y`,
`:=` after the first statement, user multi-value returns, function
literals, `range` over a slice or string, unsigned integers, char
literals, `string` struct fields, `map[string]V`, and direct method
calls are all rejected — 40 `Phase N` diagnostics in
`compiler/internal`, all for phases marked `DONE`. Of 24 idiomatic
single-package stdlib programs, 1 built.
This phase is sequenced before the stdlib completion
([Phase 10](10-stdlib-completion.md)) and before SPARK
([Phase 11](11-verification-spark.md)) by owner decision (2026-11-30):
porting more stdlib API is wasted while Go code cannot call it.

**Exit criterion:**

```sh
make conformance && \
! grep -rnE 'not supported in Phase [0-9]|await Phase [0-9]|Phase [0-9]+ supports only' \
    compiler/internal --include='*.go' --exclude='*_test.go'
```

`make conformance` passes with **no `lang:` entries** left in
`tests/conformance/KNOWN_FAILURES`, and no compiler diagnostic defers to
a numbered phase.

## Items

- [x] **Conformance harness: Go-vs-GADA differential tests**
      *Files:* `tests/conformance/` (one Go module, one `package main`
      per case dir), `tests/conformance/KNOWN_FAILURES`,
      `tools/conformance.sh`, `Makefile` (`conformance` target),
      `.github/workflows/ci.yml`
      *Verify:* `make conformance` (all cases) / `make conformance CASE=<name>`
      *Done when:* each case is built with `gada build`, run, and its
      stdout+exit code diffed against `go run` of the same source, both
      produced live (no checked-in expected output to drift). Seeded with
      every probe from the 2026-11-30 audit. A case listed in
      `KNOWN_FAILURES` (tagged `lang:<area>` or `std:<pkg>`) must fail —
      if it starts passing the gate fails until the line is removed
      (ratchet), and any unlisted failure fails the gate. The harness sets
      up the toolchain the same way locally and in CI, including the
      macOS 26+ `MACOSX_DEPLOYMENT_TARGET` pin and the Homebrew libgc
      `LIBRARY_PATH` that a bare `gada build` currently needs. Runs in CI.
      *Done (2026-11-30):* `tools/conformance.sh` + `make conformance
      [CASE=a,b]` (parallel cases, per-case logs and `summary.tsv` under
      `build/conformance/`, 60 s run timeout); the `conformance` CI job
      uploads those logs. First run: 82 cases, 16 pass, 66 listed in
      `KNOWN_FAILURES` (43 `lang:`, 23 `std:`), matching the baseline
      TSV. `std_os_ReadFile` was vacuous (read a `go.mod` that is not in
      the case dir) and now reads its own source. Only verified on
      macOS arm64 locally; a Linux-only divergence would surface as a
      red `conformance` CI job on first push.
      *Review fix (2026-11-30):* each `KNOWN_FAILURES` line also records
      the stage it fails at (`build` | `run` | `diff`); a listed case
      failing at another stage fails the gate (`STAGE` verdict).

- [x] **Statements: `++`/`--`, compound assignment, `:=` anywhere, package-level `var`/`const`**
      *Files:* `compiler/internal/translate/translate.go`, `compiler/internal/emit/emit.go`, conformance cases `lang_incdec`, `lang_compound_assign`, `lang_define_anywhere`, `lang_pkg_vars`
      *Verify:* `make conformance CASE=lang_incdec,lang_compound_assign,lang_define_anywhere,lang_pkg_vars`
      *Done when:* `i++` (incl. on fields `p.X++` and index exprs), all
      eleven `op=` forms, `:=` in any statement position (incl. inside
      `if`/`for` bodies and `if x := f(); …` heads), and top-level
      `var`/`const` blocks all match `go run`. The `_ = expr` statement
      lowers to evaluate-and-discard (closes the imperfection).
      *Done (2026-11-30):* `x++`/`x--` and the eleven `op=` forms lower
      to `x = x op y` (locals, fields, slice and map index exprs,
      floats, string `+=`); the integer bitwise/shift operators call the
      new `Gada.Core.Bits` runtime package (AUnit suite `core.bits`). A
      `:=` anywhere opens an Ada `declare … begin <rest> end;` block;
      if-init heads (also on `else if`) wrap the whole chain the same
      way; `*types.Info` types a define whose RHS shape does not
      (`ir.Assign.Types`, `ir.BinOp.Type`). Constants are inlined as
      literals at each use (iota folded); package `var`s are declared
      ahead of the subprograms, with call-initialised ones assigned at
      program start. `_ = expr` lowers to a throw-away constant
      (imperfection moved to Resolved). Fixed on the way: `%` was Ada
      `mod` (now `rem`), hex/octal/binary literals were emitted
      verbatim, `var s string` did not compile, negative constants after
      an operator needed parentheses. All four cases plus the seeds
      `lang_incdec_local`, `lang_compound_int`, `lang_forloop`,
      `lang_blank_assign` match `go run`. Deliberate gaps: an `op=` /
      `++` operand containing a call (`a[f()]++`) is rejected rather
      than evaluated twice; package-var initialisation keeps source
      order, not Go's dependency order (a forward reference fails to
      compile); a `:=` re-declaring an existing name with others
      (`a, err := f()` with `err` in scope) is the multi-return item's;
      Go names that differ only in case (`p := P{…}`) collide in Ada
      (new `docs/imperfections.md` entry). Expression `switch` (and so
      its init statement), non-counting `for` loops and
      `break`/`continue` have no lowering at all; they are scheduled as
      the control-flow item below.
      *Review fixes (2026-11-30):* the done-note above overstated four
      things, now true: a self-referential shadowing `:=` (`x := x + 1`,
      `v := v`, `if x := x*2`) compiled to an Ada self-reference — it
      now declares a hidden object and renames it (`emit/shadow.go`);
      `Gada.Core.Bits` shifts wrapped at 32 bits — they now compute
      Go's 64-bit result and raise when it does not fit GADA's 32-bit
      `int` (`docs/imperfections.md`); only constant identifiers were
      inlined — constant expressions are now folded from go/types'
      exact values; `f += 2` on a float64 and `++`/`op=` on `[]byte`
      elements did not compile — they do (byte arithmetic wraps modulo
      256). `defer` now evaluates its arguments at the defer statement
      and runs only if reached (`emit/defer.go`); a defer inside a loop
      is rejected (closures sub-item). Cases `lang_shadow_define`,
      `lang_shift_width`, `lang_const_fold`, `lang_compound_float_byte`,
      `lang_defer_semantics`. Remaining gap: a shadowing `:=` that
      changes a name between `string` and another type fails to compile
      (the emitter's per-function type tables are keyed by Go name).
      *Round 3:* a for-init that shadows the name it reads (`for y :=
      y; y < 5; y++`) failed in GNAT; its start now goes through a
      hidden object declared before the loop (case
      `lang_shadow_for_init`). Names that differ only in case (`X :=
      1; { x := X + 1 }`) printed wrong answers silently; the build now
      rejects every pair that would meet in one Ada scope
      (`compiler/internal/casefold`, cases `lang_case_names`,
      `lang_case_collision`), and renaming them is the case-names item
      below.

- [ ] **Channel receive as an ordinary expression**
      *Files:* `compiler/internal/emit/emit.go`, new conformance case `lang_recv_expr`
      *Verify:* `make conformance CASE=lang_recv_expr`
      *Done when:* `total += <-c`, `f(<-c)`, `x = <-c` and
      `fmt.Println(<-c)` match `go run`. Today `gada build` rejects a
      receive in expression position and accepts `v := <-c`. Found
      writing `benchmarks/goroutines`, 2026-12-02.

- [ ] **Control flow: expression `switch`, general `for` loops, `break`/`continue`/labels**
      *Files:* `compiler/internal/{ir,translate,emit}`, cases `lang_switch`, `lang_for_general`, `lang_break_continue`
      *Verify:* `make conformance CASE=lang_switch,lang_for_general,lang_break_continue`
      *Done when:* `switch x {…}`, tagless `switch {…}`, `switch v :=
      f(); v {…}` (init statement), multi-value cases, `fallthrough`
      and `default`; `for cond {}`, `for i := 0; i < n; i += 2`,
      `for ; ; i++`, loops whose body mutates the counter, and
      `break`/`continue` (bare and labelled, also out of a `switch` or
      `select` inside a loop) all match `go run`. Found while closing
      the statements item: none of these had a lowering or a roadmap
      item (only the counting loop `for i := a; i < b; i++` and bare
      `for {}` are emitted).
      Bare `break`/`continue` in loops shipped with the range item
      (`ir.Branch`, `compiler/internal/emit/range.go`); this item adds
      labels, `break` out of a `select`/`switch`, and the new loop
      shapes on the same loop-frame stack.

- [ ] **ADR + numeric types: sized/unsigned integers, `float32`, rune/char literals, overflow semantics**
      *Files:* `docs/adr/0012-integer-overflow-semantics.md`, `compiler/internal/{translate,emit}`, `runtime/src/gada-core-*` as needed, cases `lang_unsigned`, `lang_sized_ints`, `lang_rune_literals`, `lang_overflow`
      *Verify:* `make conformance CASE=lang_unsigned,lang_sized_ints,lang_rune_literals,lang_overflow`
      *Done when:* `int8…int64`, `uint`, `uint8…uint64`, `uintptr`,
      `float32`, `'x'`/`'\n'`/`'é'` literals and conversions between
      them match Go. The ADR settles how Go's wrap-on-overflow (signed
      *and* unsigned) maps onto Ada (modular types vs. checked types vs.
      suppressed checks) — Go does not trap, Ada does; this must be an
      explicit, recorded decision, not an accident of emission.
      *Decomposed (2026-12-01):* ADR-0012 is accepted; moving `int` off
      Ada `Integer` touches every runtime boundary that takes an index
      or a length, so the runtime types land first, then `int` alone,
      then the other kinds on the same machinery.

  - [x] **`Gada.Core.Ints`: the ADR-0012 types and wrapping operators**
        *Files:* `runtime/src/gada-core-ints.ads`, `runtime/src/gada-core-io.*` (`Print` per kind), `runtime/tests/ints_suite.*`
        *Verify:* `make -C runtime test PKG=core.ints && make coverage-gate`
        *Done when:* every type of ADR-0012 decision 1 exists; signed
        `+ - * / rem`, unary `-`, `and or xor not`, `Shl`/`Shr` and the
        truncating `To_<Kind>` conversions match `go run` vectors
        (MinInt/-1, overflow wrap, shifts at and past the width,
        `int8(300)`); `Print` renders every kind as Go's `Println` does.
        *Done (2026-12-01):* 121 `go run`-generated vectors in
        `Ints_Suite`; the unit is not `Pure` because its parent
        `Gada.Core` is not (same limit as `Gada.Core.Hash`). The
        per-kind `Print` overloads ship with the `int` switch below:
        they make an untyped `Print (5)` ambiguous, so they cannot
        land before the emitter types its integer literals.

  - [x] **Go `int` is the word-sized `Gada.Core.Ints.Int` and wraps**
        *Files:* `compiler/internal/{ir,translate,emit}`, `runtime/src/gada-core-bits.*` (retired), case `lang_overflow`
        *Verify:* `make conformance CASE=lang_overflow,lang_shift_width,lang_compound_int,lang_const_fold && make example HELLO=collections`
        *Done when:* Go `int` emits as `Gada.Core.Ints.Int` (64 bits on
        the 64-bit hosts), `+ - * % & | ^ &^ << >>` lower to operator
        syntax / `Shl` / `Shr` per ADR-0012 decision 4, runtime APIs
        that take `Integer` get a conversion at the call, and
        `docs/imperfections.md` "GADA `int` is 32 bits" is resolved.
        *Done (2026-12-01):* stdlib calls carry the Go parameter types
        (`ir.Call.ParamTypes`) so a Go `int` argument converts to the
        port's `Integer` and an `int` result back; `[]byte` element
        arithmetic now runs in `Uint8`; `Gada.Core.Bits` is retired.
        `fmt.Println` gains `Print` per integer kind, and an untyped
        constant operand is qualified (`Gada.Core.Ints.Int'(5)`).

  - [x] **Sized and unsigned integer kinds, conversions, typed constants**
        *Files:* `compiler/internal/{ir,translate,emit}`, cases `lang_sized_ints`, `lang_unsigned`, `lang_int_conversions`
        *Verify:* `make conformance CASE=lang_sized_ints,lang_unsigned,lang_int_conversions`
        *Done when:* `int8…int64`, `uint`, `uint16…uint64`, `uintptr`
        declare, compute, compare, print, shift (by signed and unsigned
        counts) and convert between each other (`T(x)` truncating, never
        raising) as `go run` does; typed constants fold to their kind.
        *Done (2026-12-01):* `ir.IntType.Kind` names the kind,
        `ir.Convert` carries `T(x)`; ADR-0012 "Implementation notes"
        records the lowering. Typed constants of every kind fold, and a
        folded define keeps its declared kind. Map keys stay `int`-only
        (one `Gada.Core.Hash` function); `float64`→integer waits on the
        float32 sub-item. `std_crc32_var`, `std_crc32_IEEE`,
        `std_adler32_Checksum` and `std_crc64_Checksum` now pass.

  - [x] **Rune and character literals**
        *Files:* `compiler/internal/{translate,emit}`, `runtime/src/gada-core-utf8.*`, case `lang_rune_literals`
        *Verify:* `make conformance CASE=lang_rune_literals`
        *Done when:* `'x'`, `'\n'`, `'é'`, `'é'` are `rune`
        (`Int32`) values that print, compare and do arithmetic as in Go,
        and `string(r)` encodes UTF-8.
        *Done (2026-12-01):* a rune literal is its code point; in a
        byte context (go/types says so) it is `Character'Val (N)`;
        `string(r)` of any integer kind calls the new
        `Gada.Core.UTF8.Encode_Rune`, and `range` over a string yields
        `Int32` runes.

  - [ ] **`byte`/`uint8` as `Uint8` outside `[]byte` storage**
        *Files:* `compiler/internal/emit`
        *Verify:* `make conformance CASE=lang_byte_arith`
        *Done when:* a scalar `byte` is `Gada.Core.Ints.Uint8` (prints
        as a number, shifts, converts), `[]byte` elements convert at
        the index/assignment boundary, and `lang_compound_float_byte`
        still passes.
        *Known failing today* (`lang_byte_arith`, listed in
        KNOWN_FAILURES; round-3 verification, 2026-12-01): a scalar
        byte/uint8 is an Ada `Character`, so `b << n` / `b >> n` are
        rejected by the emitter, and a counting loop
        `for i := uint8(250); i < 255; i++` (mismatched range types),
        unary `-b` / `^b`, and `fmt.Println(b)` fail at the GNAT
        compile.

  - [ ] **Defined types over the sized and unsigned integer kinds**
        *Files:* `compiler/internal/{translate,emit}`, case `lang_defined_int`
        *Verify:* `make conformance CASE=lang_defined_int`
        *Done when:* `type T int16`, `type T uint64`, `type T byte`
        declare, compute, convert and print at their underlying kind
        (parameters, fields, slice elements, constant initialisers),
        and `lang_defined_int` leaves `KNOWN_FAILURES`.
        *Found (2026-12-01, review of the numeric-types work):* such a
        type had no Ada declaration, so a constant initialiser
        (`var b Big = 1`) declared a Go-`int` variable that wrapped at
        the wrong width and sign, silently. `gada build` now rejects
        the type declaration (only defined types over `int` are
        accepted) until this sub-item lowers it.

  - [ ] **`float32`, float printing and float↔integer conversion**
        *Files:* `compiler/internal/{translate,emit}`, `runtime/src/gada-core-*`, `docs/adr/` (float-to-int decision ADR-0012 left open), case `lang_float32`
        *Verify:* `make conformance CASE=lang_float32`
        *Done when:* `float32` arithmetic rounds to single precision,
        `fmt.Println` prints float32/float64 with Go's shortest
        round-trip formatting, and `int(f)` / `float64(i)` follow the
        recorded decision.

  - [x] **Stdlib cases unlocked by unsigned kinds**
        *Files:* `compiler/internal/translate/stdlib.go`, `tests/conformance/KNOWN_FAILURES`
        *Verify:* `make conformance CASE=std_crc32_var,std_crc32_IEEE,std_adler32_Checksum,std_strconv_ParseInt`
        *Done when:* every `KNOWN_FAILURES` entry whose only blocker
        was an unsupported integer kind passes or is re-tagged with its
        next blocker.
        *Done (2026-12-01):* no `lang:numeric` line is left.
        `std_crc32_var`, `std_crc32_IEEE`, `std_adler32_Checksum` and
        `std_crc64_Checksum` pass (a port's integer result is
        value-converted to its `Gada.Core.Ints` kind);
        `std_strconv_ParseInt` / `std_idiom_strconv_basic` are now
        `std:strconv` (ParseInt/ParseBool missing),
        `std_bufio_NewReader` and `std_idiom_hash_crc_fnv`
        `lang:methods`. Passing a sized kind *into* a port that takes
        an `Interfaces` type (`crc32.Update(crc, …)`) still needs a
        boundary conversion; no case exercises it yet.

- [ ] **`range` over slices, arrays, strings, integers, channels**
      *Files:* `compiler/internal/emit/emit.go`, cases `lang_range_slice`, `lang_range_string`, `lang_range_int`, `lang_range_chan`
      *Verify:* `make conformance CASE=lang_range_slice,lang_range_string,lang_range_int,lang_range_chan`
      *Done when:* all `for k, v := range x` shapes match Go, including
      UTF-8 rune decoding with byte offsets for strings and Go 1.22
      per-iteration loop variables.
      *Decomposed (2026-11-30):* arrays turned out to have no
      representation at all (`[N]T` is rejected by the translator), so
      ranging over them waits on a sub-item that adds the type itself.

  - [x] **Range over slices, strings, `int` and channels; bare `break`/`continue`**
        *Files:* `compiler/internal/{ir,translate}`, `compiler/internal/emit/range.go`, `runtime/src/gada-core-utf8.*`, cases `lang_range_slice`, `lang_range_string`, `lang_range_int`, `lang_range_chan`
        *Verify:* `make conformance CASE=lang_range_slice,lang_range_string,lang_range_int,lang_range_chan`
        *Done when:* every `for k, v := range` / `for k := range` /
        `for range` shape and the `=` form match `go run` over those four
        kinds, with break/continue.
        *Done (2026-11-30):* the translator records the range
        expression's type (`ir.RangeStmt.XType`); every shape lowers to
        a hidden once-evaluated range value, a hidden cursor and an inner
        per-iteration `declare` of the Go variables, which gives Go 1.22
        per-iteration variables and keeps body assignments to k/v from
        moving the iteration. Strings decode by rune through the new
        `Gada.Core.UTF8.Decode_Rune` (byte offsets; invalid bytes →
        U+FFFD, width 1; AUnit suite `core.utf8`). The `=` form assigns
        the existing variables (maps included). Bare `break`/`continue`
        (new `ir.Branch`) lower for every emitted loop, range and `for`:
        a named-loop `exit` and a `goto` to a label before the cursor
        advance. The seed cases `lang_runes` and `lang_slice_lit` now
        pass. Deliberate gaps: the rune value is an `Integer` and rune
        literals (`'b'`) are not accepted — the numeric-types item adds
        `rune`; the per-iteration freshness is only observable through
        closures or `&v`, which the closures/methods items bring (no
        case can observe it yet); a `break` inside a `select` or type
        switch, labelled forms, `goto`/`fallthrough` are the
        control-flow item's; ranging over a `[]string`/`[]byte` vector
        snapshots its elements (new `docs/imperfections.md` entry, the
        composites item); a range over a map still needs a map
        variable.
        *Review fix (2026-11-30):* the hidden range state (`Index_N`,
        `Count_N`, …) could capture a user identifier of the same name;
        every emitter-invented name is now `Gada_<Kind>_N`, a namespace
        no Go identifier maps to (`adaIdent`, case `lang_hidden_names`).

  - [ ] **Fixed-size arrays `[N]T`, and range over them**
        *Files:* `compiler/internal/{ir,translate,emit}`, cases `lang_arrays`, `lang_range_array`
        *Verify:* `make conformance CASE=lang_arrays,lang_range_array`
        *Done when:* `[N]T` and `[...]T{…}` locals, parameters, results
        and struct fields, zero values (`var a [3]int`), indexing (read
        and write), `len(a)`, value-copy assignment and `==`, and
        `for i, v := range a` (which ranges over a copy of the array, so
        writes during the loop are not seen; `range &a` / `range a[:]`
        see them) match Go. Removes the "fixed-size array types not
        supported in Phase 2" diagnostic. The `[N]byte` results of the
        crypto ports keep mapping to `[]byte` until this lands.

- [x] **User multi-value returns, named results, blank identifiers**
      *Files:* `compiler/internal/emit/emit.go`, cases `lang_multi_return`, `lang_named_results`, `lang_blank`
      *Verify:* `make conformance CASE=lang_multi_return,lang_named_results,lang_blank`
      *Done when:* `func f() (int, error)`, `return a, b`, `x, err := f()`,
      `_, err := f()`, named results with bare `return`, and
      multi-value forwarding `g(f())` match Go.
      *Done (2026-11-30):* a function with two or more results lowers to
      an Ada procedure with trailing `out` parameters — the shape the
      stdlib (value, error) ports already have, so user and stdlib call
      sites share one path (`compiler/internal/emit/multi.go` records
      the choice). Named results are the out parameters (zeroed on
      entry; bare `return`; `return b, a` goes through constants first),
      a named single result is a local; string results are
      `Unbounded_String` out parameters. Call sites: `x, err := f()`
      (any arity, `_` as a Discard local, and a redeclared name —
      `n, err := g()` with `err` in scope, new `ir.Assign.Redeclared` —
      writes the existing variable), `x, err = f()` (non-variable
      targets via temps), a discarded `f()` statement, `return f()`
      straight into the out parameters, and forwarding `g(f())` /
      `fmt.Println(f())` hoisted into a block of temps (statement heads,
      define RHS, if conditions and if-init; not folded into `elsif`).
      Also: parallel `x, y := a, b` and `x, y = y, x`, blank parameters,
      and package-level `var _ = f()`. All three cases match `go run`;
      the seed `lang_multi_ret_err` now builds and is re-tagged
      `std:fmt` (`fmt.Println` of an error), `std_strconv_ParseInt`
      `lang:numeric` (int64 result). Deliberate gaps: methods with
      multiple results (methods item); a forward inside a loop
      condition is rejected; a parallel `:=` re-assigning an existing
      name is rejected; package-level `var a, b = f()` stays rejected;
      a hoisted forward runs before the statement's other calls (new
      `docs/imperfections.md` entry on Go call order); a deferred write
      to a *single* named result after `return x` is lost (needs a
      deferred closure — closures item below; multi-result functions
      already get Go's order from out-parameter copy-back).
      *Review fixes (2026-11-30):* "zeroed on entry" was false for
      struct, slice, map and channel results (garbage, the caller's
      value, or an alias of an argument); every named result now starts
      at Go's zero, an out actual the call also reads (`v, ok = f(v)`)
      or that is a package variable goes through a temp, and a tuple
      assignment evaluates its targets' index operands before any store
      (`i, a[i] = f()`). Cases `lang_named_results_zero`,
      `lang_tuple_assign_order`. *Round 3:* that capture only covered
      indices reading a plain-identifier target; every non-literal
      index operand of a target is now captured before any store, so
      `p.X, ps[p.X] = 1, 7` and `a[0], a[a[0]] = f()` match Go (case
      `lang_tuple_assign_targets`). Pointer-indirection targets (`*p`)
      have no lowering yet (pointers to non-receiver values are the
      methods item's).

- [ ] **ADR + function literals and closures**
      *Files:* `docs/adr/0013-closure-representation.md`, `compiler/internal/{ir,translate,emit}`, cases `lang_closure_capture`, `lang_closure_escape`, `lang_defer_recover_closure`, `lang_go_closure`, `lang_defer_named_result`
      *Verify:* `make conformance CASE=lang_closure_capture,lang_closure_escape,lang_defer_recover_closure,lang_go_closure,lang_defer_named_result`
      *Done when:* `func(){…}` literals capture by reference, may escape
      (returned, stored, passed to goroutines), and the idioms
      `defer func(){ if r := recover(); r != nil {…} }()` and
      `go func(){…}()` match Go. The ADR records the capture
      representation (GC-allocated environment records) and its
      Ravenscar/SPARK-mode implications. Includes `defer func(){ err = … }()`
      modifying named results: multi-result functions already lower to
      out-parameter procedures whose defers run before copy-back
      (multi-value item); a single named result is an Ada function local
      returned by value, so `return x` must assign it before the defers
      run (case `lang_defer_named_result`).
      Decomposed per ADR-0013 (accepted 2026-11-30), in the owner's
      order: non-escaping literals and `defer` fixes, then collector
      roots, then closure objects, then `defer` in a loop.

  - [x] **Non-escaping function literals as nested subprograms**
        *Files:* `compiler/internal/{ir,translate,emit}`, cases `lang_closure`, `lang_panic_str`, `lang_closure_capture`, `lang_defer_recover_closure`, `lang_defer_named_result`
        *Verify:* `make conformance CASE=lang_closure,lang_panic_str,lang_closure_capture,lang_defer_recover_closure,lang_defer_named_result`
        *Done when:* a literal that is a `defer` operand, is called
        immediately, or is bound once to a local used only in call
        position (and not referenced from an escaping literal) lowers to
        a nested Ada subprogram that reads and writes the enclosing
        variables directly (ADR-0013 decisions 1, 2, 7). Its call
        arguments are snapshotted where the `defer` executes.
        `recover()` in a deferred literal recovers. A deferred literal
        that assigns a named result changes what the caller sees, for
        single and multiple results. Every other literal is still
        rejected with a diagnostic that names it as escaping and cites
        this item. `-mode=spark` accepts these forms (decision 10).
        *Notes (2026-12-02):* the rejection cites the sub-item "Escaping
        closures as GC-allocated closure objects", which lifts it. The
        compiler has no `-mode=spark` yet; the lowering takes no access
        value and allocates nothing, so nothing is left to accept once
        the mode lands (Phase 11). A deferred call reaches only
        variables declared in the function's declarative region (a
        later top-level `:=` is hoisted there when that is
        unobservable); the remaining shapes, and literals in `for`
        clauses and `select` cases, are rejected and logged in
        `docs/imperfections.md`.

  - [x] **Collector roots for goroutines**
        *Files:* `runtime/src/gada-async-{scheduler,context}.*`, `runtime/src/gada-core-memory*`, `runtime/src/gada_core_memory_roots.c`, `runtime/tests/`
        *Verify:* `make test` (new collector-root tests in the scheduler and memory suites) and `make coverage-gate`
        *Done when:* scheduler worker threads register with libgc.
        Cothread stacks are scanned, and the live stack is reported to
        libgc on each context switch. A spawned goroutine's pending
        entry lives in scanned storage. A test keeps an object reachable
        only from a parked goroutine's stack and only from a
        not-yet-started goroutine, forces `GC_gcollect`, and checks that
        it survives. This is the precondition in ADR-0013 decision 8,
        and it must land before escaping closures.

  - [x] **Context switches on different workers do not serialise**
        *Files:* `runtime/src/gada_core_memory_roots.c`, `runtime/src/gada-async-context.*`, `runtime/bench/scheduler_bench.adb`
        *Verify:* `make -C runtime bench | awk '/Scheduler_Yield-/ {a=$3} /Scheduler_Yield_8W-/ {b=$3} END {print a, b; exit !(b > 0 && b <= a)}'`
        and `make test`
        *Done when:* independent goroutines on different workers no
        longer wait for each other on every switch, and the
        collector-root tests still pass on macOS and Linux.
        *Done (2026-12-02):* libgc's stack pointer corrector replaced the
        allocator lock, and the stack header replaced the protected hash
        map (ADR-0013, "Collector roots").

  - [ ] **Escaping closures as GC-allocated closure objects**
        *Files:* `runtime/src/gada-core-funcs.*`, `runtime/src/gada-async-scheduler.*`, `compiler/internal/{translate,emit}`, cases `lang_closure_escape`, `lang_go_closure`, `lang_goroutine_closure`, `lang_closure_loopvar`, `lang_closure_string_capture`
        *Verify:* `make conformance CASE=lang_closure_escape,lang_go_closure,lang_goroutine_closure,lang_closure_loopvar`
        *Done when:* ADR-0013 decisions 3–6, 8 and 9 hold.
        - Func types are an interface plus a class-wide access type per
          signature (`Gada.Core.Funcs.Thunk` for `func()`), and `nil`
          is `null`.
        - Captured variables live in GC cells named through `renames`.
        - Three-clause loop variables get a fresh cell per iteration.
        - `go` builds a `Thunk` and calls `Spawn (Thunk_Ref)`. The
          per-site `Go_Closure_<n>` record and its unchecked
          conversions are removed.
        - Named functions and methods can be used as func values.
        - `package main` is a library-level package.
        - An escaping capture of a non-GC-native type is rejected
          through the single "is GC-native" predicate, and
          `lang_closure_string_capture` is listed in KNOWN_FAILURES
          (`lang:closure_string_capture`).
        - `-mode=spark` rejects escaping literals and names the line.

  - [ ] **`defer` inside a loop**
        *Files:* `compiler/internal/emit/defer.go`, `runtime/src/gada-core-defer.*`, case `lang_defer_loop`
        *Verify:* `make conformance CASE=lang_defer_loop`
        *Done when:* `for i := range 3 { defer fmt.Println(i) }` (and a
        defer in a `for cond {}` body) registers one deferred call per
        executed iteration, each with the arguments of its iteration,
        and they run in LIFO order at function exit, matching `go run`;
        the "defer inside a loop is not supported yet" diagnostic is
        removed. Found fixing review finding 8 (2026-11-30): defer
        sites are static `Defer_Block`s of the function's declarative
        region, armed by their defer statement with the arguments
        captured there (`compiler/internal/emit/defer.go`), which models
        every defer that executes at most once per call; a per-iteration
        defer needs a dynamic list of deferred closures over captured
        environments, i.e. this item's representation. Until then the
        compiler rejects it rather than run it once at exit.

- [ ] **Strings and composites as data: `string` fields, `map[string]V`, `[]string{…}`, elided/nested literals, slice-of-slice**
      *Files:* `compiler/internal/emit/{emit,struct}.go`, `runtime/src/gada-core-maps.*`, `runtime/src/gada-core-hash.*` (SipHash-1-3 `Hash_String`), cases `lang_struct_string`, `lang_map_string`, `lang_composite_lits`, `lang_slice_of_slice`
      *Verify:* `make conformance CASE=lang_struct_string,lang_map_string,lang_composite_lits,lang_slice_of_slice`
      *Done when:* structs with `string`/slice/map/struct fields,
      `map[string]V` and `map[K]string`, `[]string{"a","b"}`,
      `[][]int{{1},{2,3}}` and elided element types all match Go. Closes
      the "String-keyed maps", "Slice-of-slice" and "struct string
      field" deferrals from Phases 2 and 4.
      - [ ] **Nil maps panic on write** — `var m map[int]int; m[1] = 2`
        must panic ("assignment to entry in nil map", exit 2) instead of
        silently allocating. *Verify:* `make conformance
        CASE=lang_nil_map_write` (leaves `KNOWN_FAILURES`).

- [ ] **Methods: direct calls, pointer receivers, stdlib-typed values, pointers to stdlib types, package-level stdlib vars**
      *Files:* `compiler/internal/{translate/stdlib.go,emit/emit.go,emit/struct.go}`, cases `lang_direct_methods`, `lang_ptr_receiver`, `std_method_values` (e.g. `h := sha256.New(); h.Write(b)`, `wg.Done()`), `std_ptr_types` (`sc := bufio.NewScanner(r)`), `std_pkg_vars` (`base64.StdEncoding.EncodeToString`, `binary.BigEndian.Uint32`)
      *Verify:* `make conformance CASE=lang_direct_methods,lang_ptr_receiver,std_method_values,std_ptr_types,std_pkg_vars`
      *Done when:* non-interface method calls (value and pointer
      receivers, `c := &C{}; c.Inc()`), method calls on any `Gada.Std`
      type, `*pkg.T` values, and selector chains through package-level
      variables all lower correctly. Removes the "only interface
      (dispatching) methods are callable yet" and "pointer type over
      *ir.NamedType not supported" diagnostics.

  - [x] **Package var of a struct type with methods, initialised by a call**
        *Files:* `compiler/internal/emit`, case `lang_struct_var_init`
        *Verify:* `make conformance CASE=lang_struct_var_init`
        *Done when:* `var o = origin()` where `origin` returns a struct
        type with methods builds and matches `go run`, and
        `lang_struct_var_init` leaves KNOWN_FAILURES. Today the var is
        declared in `Main_Types` before the function's spec, so the
        object declaration freezes the tagged type and GNAT rejects
        `function Origin return Point` ("this primitive operation is
        declared too late"). Loud, pre-existing; found in the round-3
        verification (2026-12-01, `docs/imperfections.md`).
        *Done (2026-12-01):* `Main_Types`' spec now declares the plain
        function specs before the package vars, so `function Origin
        return Point` is a primitive declared before `O : Point`
        freezes the type. Fixed with the forward-call item below.
        Regression test `TestEmitMainTypesSpecsPrecedeGlobals`
        (`compiler/internal/emit/forward_test.go`).

- [ ] **`fmt` routed through `Gada.Std.Fmt` for every supported type**
      *Files:* `compiler/internal/ir/stdlib.go` (add `"fmt"`), `compiler/internal/emit/emit.go`, `runtime/src/gada-std-fmt.*`, cases `std_fmt_println_types`, `std_fmt_sprintf`, `std_fmt_errorf`, `std_fmt_fprintf`
      *Verify:* `make conformance CASE=std_fmt_println_types,std_fmt_sprintf,std_fmt_errorf,std_fmt_fprintf`
      *Done when:* the Phase 1 `Gada.Core.IO` special case is retired;
      `Println`/`Printf`/`Sprintf`/`Sprint*`/`Errorf`/`Fprint*` accept
      `bool`, `error`, all integer and float kinds, strings, slices,
      maps, structs (`%v`/`%+v`) and `Stringer`/`error` values.
      `Gada.Std.Fmt.Arg` carries integers at full width: its `Int_Arg`
      is still a 32-bit `Integer`, so `fmt.Sprintf("%d", 1<<40)` must
      print 1099511627776, not raise (ADR-0012; docs/imperfections.md,
      the resolved "GADA `int` is 32 bits" entry).
      *Progress (2026-12-01):* `fmt.Println` prints an `error` value
      (`Gada.Std.Errors.Image`: `<nil>` or its text) and `err.Error()`
      calls the dispatching `Gada.Std.Errors.Message`; cases
      `std_errors_New`, `lang_multi_ret_err` and `std_idiom_net_dial`
      pass. `fmt.Println` also evaluates every operand before printing
      any (`Gada.Core.IO.Image`; case `lang_println_eval_order`). Still
      open: `Sprintf`/`Sprint*`/`Errorf`/`Printf`/`Fprint*` (`fmt` is
      not routed through `Gada.Std.Fmt`, so `fmt.Sprintf` fails at
      GNAT with `"Fmt" is undefined`), and `bool`/float operands.

- [ ] **`panic(any)` / `recover()` values**
      *Files:* `compiler/internal/emit/emit.go`, `runtime/src/gada-core-panic.*`, case `lang_panic_values`
      *Verify:* `make conformance CASE=lang_panic_values`
      *Done when:* `panic("msg")`, `panic(err)`, `panic(fmt.Sprintf(…))`
      and the recovered value (`r.(string)`, `r.(error)`) match Go,
      including the uncaught-panic message and exit code 2. Closes the
      "Phase 2 panic payload type is fixed at Integer" imperfection.
      *Already in place (round-3 review, 2026-12-01):* every Go main
      routes an escaping exception to `Gada.Core.Process`, which
      writes `panic: <v>` / `panic: runtime error: …` as the first
      stderr line and exits 2 (an Integer payload's image is the
      exception message; ADR-0011 amended). Cases `lang_panic_exit`,
      `lang_runtime_error_exit`, `lang_panic_recover_exit`. Left for
      this item: the message of a non-Integer payload.
      *Progress (2026-12-01):* the payload is Go's `any`
      (`Gada.Std.Any_Values.Any_Value`; `Gada.Core.Panic` instantiated as
      `Panic_Of_Any`): panic of every predeclared integer kind, float64,
      bool, string and error values; recover() as an `any` that prints,
      compares (`== nil`, `== 3`, `== ErrSentinel`), type-asserts
      (single and comma-ok) and type-switches; the uncaught report is
      Go's `panic: <v>` (strings as is, errors by their text, runtime
      errors `runtime error: …`, a re-panic chain as `panic: 10
      [recovered]` followed by `panic: 20`). Case `lang_panic_values` passes.
      `r.(error).Error()` works since the `std_errors_New` fix
      (2026-12-01). Still open before this item is done:
      `panic(fmt.Sprintf(…))` (and the re-panic idiom
      `panic(fmt.Sprintf("…%v", r))`) waits on the `std:fmt` gap
      (`std_fmt_Sprintf`, the `fmt` item above); values of
      user-defined types are rejected at build
      (`docs/imperfections.md`, "`any` values model only the
      predeclared types and error").

  - [x] **`recover()` with no panic in flight returns nil**
        *Files:* `runtime/src/gada-core-panic.*`, `compiler/internal/emit`, case `lang_recover_no_panic`
        *Verify:* `make conformance CASE=lang_recover_no_panic`
        *Done when:* `fmt.Println(recover())` outside a panic prints
        `<nil>` and `recover() != 0` is true for that nil (Go compares
        an `any` holding nil with `int(0)`), so a deferred counter
        that runs on every call counts every call, and
        `lang_recover_no_panic` leaves KNOWN_FAILURES. Today `Recover`
        returns the payload instantiation's `Default` (0), so the case
        prints `0` and `400 20` instead of `<nil>` and `400 40` with
        exit 0 on both sides — a silent wrong answer. Part of the
        `any`-typed payload this item introduces; found by the
        verifier (2026-12-01, `docs/imperfections.md`).
        *Done (2026-12-01):* recover() returns a
        `Gada.Std.Any_Values.Any_Value`, nil when nothing is recovered;
        `recover() != 0` compares that `any` with a boxed `int(0)`.

  - [x] **`recover()` stops a panic only when called directly by a deferred call the panic ran**
        *Files:* `runtime/src/gada-core-panic.*`, `compiler/internal/emit/defer.go`, cases `lang_recover_indirect`, `lang_recover_nested_defer`
        *Verify:* `make conformance CASE=lang_recover_indirect,lang_recover_nested_defer`
        *Done when:* a `recover()` in a helper the deferred function
        calls, or in a call deferred by a function that itself runs
        as a deferred call and returns normally, returns nil and
        leaves the panic in flight (Go prints `panic: 5` / `panic: 9`
        and exits 2), and both cases leave KNOWN_FAILURES. Today
        `Gada.Core.Panic.Recover` pops the goroutine's pending panic
        from any frame, so both programs recover and exit 0 — silent.
        Found by the verifier (2026-12-01, `docs/imperfections.md`).
        *Done (2026-12-01):* every function with deferred calls
        snapshots `Panic_Of_Any.Depth` on entry; its deferred-call
        closure arms a one-shot recover token (`Arm_Recover`) only for a
        deferred function that calls recover() itself and only while a
        panic newer than the frame's snapshot is in flight; that
        function takes the token on entry and `Recover (Token)` honours
        it once. State is per goroutine (`Gada.Core.Panic`'s slot).

  - [x] **A panic raised inside a deferred call is an ordinary, recoverable panic**
        *Files:* `runtime/src/gada-core-defer.*`, `compiler/internal/emit/defer.go`, cases `lang_panic_in_defer`, `lang_repanic_in_defer`
        *Verify:* `make conformance CASE=lang_panic_in_defer,lang_repanic_in_defer`
        *Done when:* `panic(v)` inside a deferred call — while the
        function returns normally, or after the deferred call recovered
        an earlier panic — unwinds to the caller's deferred calls and
        can be recovered there, matching `go run`, and both cases leave
        KNOWN_FAILURES. Today `Gada.Core.Defer.Finalize` calls the
        deferred `Op.all`, and Ada (RM 7.6.1) turns an exception that
        escapes `Finalize` into `Program_Error` ("finalize/adjust raised
        exception"), which no `recover()` catches: the program dies
        with exit 2 where Go exits 0. Found by the verifier
        (2026-12-01, `docs/imperfections.md`).
        *Done (2026-12-01):* the deferred-call closure catches the
        panic (`Deferred_Raise`: it replaces the frame's older panic,
        whose text joins the report chain) and lets Ada raise its
        `Program_Error`; the frame handler (`Settle`) and main's
        (`Main_Exit`) treat that as the recorded Go panic, so later
        deferred calls and callers can recover it. A recovered panic
        that came after a completed `return` keeps the returned values
        (case `lang_panic_after_return`).

  - [x] **Runtime errors are recoverable panics**
        *Files:* `runtime/src/gada-core-panic.*`, `compiler/internal/emit/defer.go`, case `lang_recover_runtime_error`
        *Verify:* `make conformance CASE=lang_recover_runtime_error`
        *Done when:* an index out of range and an integer divide by zero
        inside a function with a deferred `recover()` are recovered
        (the function returns its zero result) as in Go, and
        `lang_recover_runtime_error` leaves KNOWN_FAILURES. Today they
        raise `Constraint_Error`, not `Gada.Core.Panic.Panicking`, so
        `Recover` sees no pending panic and the program exits 2 where
        Go exits 0. The unrecovered path already matches Go
        (`lang_runtime_error_exit`). Found by the verifier (2026-12-01,
        `docs/imperfections.md`).
        *Done (2026-12-01):* a frame with deferred calls turns a
        `Constraint_Error` into a pending panic before they run
        (`Capture`), whose value is a `runtime.Error` with Go's text
        (`runtime error: index out of range [5] with length 3` — the
        slice runtime now checks the index against the length, not the
        capacity — `runtime error: integer divide by zero`, and a failed
        `any` assertion's `interface conversion: …`). Other Ada
        exceptions (`Storage_Error`, a genuine `Program_Error`) are not
        Go panics and are never recovered.

  - [x] **An unrecovered panic in a goroutine ends the program**
        *Files:* `runtime/src/gada-async-scheduler.adb` (`Goroutine_Trampoline`), `runtime/src/gada-core-panic.*` (`Goroutine_Exit`), `compiler/internal/emit/emit.go`, cases `lang_goroutine_panic`, `lang_goroutine_panic_wg`
        *Verify:* `make conformance CASE=lang_goroutine_panic,lang_goroutine_panic_wg`
        *Done when:* a goroutine whose panic nothing recovers runs its
        deferred calls, writes `panic: <v>` to stderr and exits the
        whole program with status 2, as Go does, and
        `lang_goroutine_panic` leaves KNOWN_FAILURES. Before the fix
        `Goroutine_Trampoline` swallowed the exception (`when others =>
        null`): the case printed `main finished` and exited 0, and a main
        that waits on the goroutine with a `sync.WaitGroup` hung
        instead. Found by the verifier (2026-12-01,
        `docs/imperfections.md`).
        *Done (2026-12-01):* the trampoline hands the escaping exception
        to `Gada.Async.Scheduler`'s unhandled-exception handler on the
        goroutine itself (nothing unwinds into libco); the default is
        `Gada.Core.Process.Unhandled`, and a generated main with a panic
        instance installs `Panic_Of_Any.Goroutine_Exit` after
        `Scheduler.Init`, which reports like main's crash handler
        (report chain included) and exits 2. New case
        `lang_goroutine_panic_wg` covers the WaitGroup shape.

  - [x] **The verifier's follow-up findings on panic, recover and runtime errors**
        *Files:* `runtime/src/gada-core-{panic,process,slices,ints,io}.*`, `runtime/src/gada-async-{scheduler,channels*}.*`, `runtime/src/gada-std-{any_values,errors}.*`, `compiler/internal/emit/{emit,anyval,defer}.go`, cases `lang_panic_nested_deep`, `lang_goroutine_runtime_error`, `lang_panic_after_return`, `lang_recover_method_helper`, `lang_recover_error_assert`, `lang_panic_nil_interface`, `lang_slice_bounds`, `lang_main_head_panic`, `lang_main_head_recover`, `lang_goroutine_panic_wake`, `lang_goroutine_runtime_error_wake`, `lang_select_forever`, `lang_stack_overflow`, `lang_chan_closed_panic`, `lang_println_eval_order`
        *Verify:* `make conformance CASE=lang_panic_nested_deep,lang_goroutine_runtime_error,lang_panic_after_return,lang_recover_method_helper,lang_recover_error_assert,lang_panic_nil_interface,lang_slice_bounds,lang_main_head_panic,lang_main_head_recover,lang_goroutine_panic_wake,lang_goroutine_runtime_error_wake,lang_select_forever,lang_stack_overflow,lang_chan_closed_panic,lang_println_eval_order`
        *Done when:* every finding of the 2026-12-01 verifier rounds on
        this branch that is a divergence from `go run` is fixed with a
        regression test, each silent one first.
        *Done (2026-12-01):* more than 16 nested panics (the pending
        stack grows; the overflow used to be a runtime error a deferred
        recover() stopped, returning nil); a goroutine runtime error
        that crossed no frame with deferred calls (Goroutine_Exit took
        it for a recovered panic, exit 0); `return v` with a single
        named result followed by a recovered panic in a deferred call
        (returned the zero value); a helper of a method that shares a
        recovering method's name recovered through a deferred interface
        call; `r.(error)` without an errors import (missing with
        clause); `panic(e)` of a nil error or `any` (recover() saw nil);
        reslicing past the capacity (a view past the backing array) and
        Go's text for slice-bounds, negative-index and negative-shift
        errors; a panic in one of main's leading `:=` initialisers
        (escaped main's handler, exit 1); a panicking goroutine whose
        deferred call woke main (main exited 0 first; Exit_Main now
        waits as Go's runtime.main does); `select {}` (raised at once;
        now blocks); a stack overflow ran deferred calls (now Go's
        fatal error); closed-channel panics (unrecoverable, internal
        text); `fmt.Println` printed operands before a later one
        panicked; a nested deferred call dropped the `[recovered]`
        line of the report chain; `err.Error()` and `fmt.Println(err)`
        (now build: `std_errors_New`, `lang_multi_ret_err`,
        `std_idiom_net_dial` pass). Left open, loud and recorded:
        `fmt.Sprintf` and the rest of `fmt` outside `Println` (the
        `fmt` item above; `docs/imperfections.md`).

  - [x] **A receive from a closed, drained channel yields the zero value**
        *Files:* `runtime/src/gada-async-channels-{bounded,unbounded}.*`, `runtime/src/gada-async-selector.ads`, `compiler/internal/emit/emit.go` (`emitChannelInstantiations`), `runtime/tests/channels{,_unbounded}_suite.adb`, case `lang_chan_closed_zero`
        *Verify:* `make conformance CASE=lang_chan_closed_zero && make -C runtime test PKG=async.channels.bounded && make -C runtime test PKG=async.channels.unbounded`
        *Done when:* `<-c` and `v, ok := <-c` on a closed, drained
        channel (unbuffered or buffered, plain, comma-ok, a receiver
        parked when `close` runs, select) deliver the element type's
        zero value, as Go does.
        *Done (2026-12-01):* found by the verifier (probe `x02`,
        `c := make(chan int); close(c); u := <-c` printed stack garbage
        such as `4369832660`, and a drained buffered channel printed its
        last element). Silent, and pre-existing (it reproduces at
        `14fbe7c`, before this branch): the runtime left `Receive`'s `out`
        parameter unwritten on the closed path, assuming the emitter
        zeroed the Go variable, but a by-copy (scalar) `out` parameter
        is copied back on return, so the caller got whatever the
        uninitialised formal held. Both channel generics now take a
        `Default_Element` formal (the Go zero) and write it on every
        closed path (`Receive`, the parked-receiver wake in `Close`,
        `Try_Receive`); the emitter passes `zeroLiteralOf (T)`, the same
        literal as the matching `Selectors_Of_<T>`, whose formal package
        now ties the two together.

  - [ ] **Goroutine stack overflow: a guard page, then deep finite recursion**
        *Files:* `runtime/src/gada-async-scheduler.adb` (goroutine `Context.Make`, `Stack_Size => 256 * 1024`), `runtime/src/gada-async-context.*`, `runtime/src/vendor/libco/settings.h` (`LIBCO_MALLOC` is plain `malloc`), case `lang_goroutine_deep_rec` (to add)
        *Verify:* `make conformance CASE=lang_goroutine_deep_rec`, run at
        least 20 times (`for i in $(seq 20); do make conformance
        CASE=lang_goroutine_deep_rec || break; done`) and inside a full
        `make conformance`, where the overflow has gone unnoticed.
        *Done when:* this program behaves as in Go (prints 200000, exit
        0) on every run, and a goroutine that overflows its stack fails
        with Go's `fatal error: stack overflow` (exit 2) on every run:

        ```go
        func f(n int) int { if n == 0 { return 0 }; return f(n-1) + 1 }
        func w(ch chan int) { ch <- f(200000) }
        func main() { ch := make(chan int); go w(ch); v := <-ch; fmt.Println(v) }
        ```

        *Found (verifier, 2026-12-01, probe `g_deep_rec`):* every
        goroutine runs on a fixed 256 KiB libco stack allocated with plain
        `malloc` — no guard page. 200000 frames run megabytes past its
        end. Usually that reaches unmapped memory and the program ends
        in `fatal error: stack overflow`, exit 2 (98 of 98 standalone
        runs, 68 of them in parallel). But in 2 of 3 full
        `make conformance` runs the same binary printed 200000 and exited
        0: most likely the overflow landed in mapped memory and wrote
        over it unnoticed, so a goroutine stack overflow can silently
        corrupt the heap. That nondeterminism is why the case is not in
        the corpus yet: the KNOWN_FAILURES ratchet needs a stable
        result. The same recursion in main runs on the process stack and
        passes. Order: first a guard page below every goroutine stack
        (an mmap-based stack in `gada_core_memory_roots.c` with a
        `PROT_NONE` low page, as libco's OpenBSD path already maps its
        stacks; check libgc root registration for the stacks), which
        makes overflow deterministic and lets the case join
        KNOWN_FAILURES at stage `run`; then growable or lazily committed
        stacks so the recursion itself works. Recorded in
        `docs/imperfections.md`.

- [ ] **Generics: type parameters on functions and types**
      *Files:* `docs/adr/0015-generics-lowering.md`, `compiler/internal/{translate,emit}`, cases `lang_generic_funcs`, `lang_generic_types`, `lang_constraints`
      *Verify:* `make conformance CASE=lang_generic_funcs,lang_generic_types,lang_constraints`
      *Done when:* generic functions and types with `any`,
      `comparable`, union and method constraints match Go. Needed for
      100% of the claimed stdlib surface (`sync.OnceValue[T]`,
      `atomic.Pointer[T]`, `slices`/`maps`-style helpers). The ADR
      records the lowering (Ada generic instantiation per type-argument
      set vs. dictionary passing).

- [ ] **Go names that differ only in case: rename instead of reject**
      *Files:* `compiler/internal/{casefold,emit}`, cases `lang_case_collision`, `lang_case_names`
      *Verify:* `make conformance CASE=lang_case_collision,lang_case_names`
      *Done when:* two Go objects whose Ada names fold together and meet
      in one Ada scope (`X`/`x` in nested blocks, `p := P{…}`,
      `func (c *C)`) are renamed deterministically by the emitter
      instead of rejected by `internal/casefold`, `lang_case_collision`
      matches `go run` and leaves KNOWN_FAILURES, and `lang_ptr` /
      `lang_method_ptr` are re-tagged to their next blocker. Found in
      the round-3 review (2026-12-01): the nested-scope shape printed
      wrong answers silently, so it is rejected until then
      (`docs/imperfections.md`).

  - [ ] **A main local that shadows a package-level function**
        *Files:* `compiler/internal/emit`, case `lang_shadow_func`
        *Verify:* `make conformance CASE=lang_shadow_func`
        *Done when:* `first := 10` inside `main`, with `func first()`
        at package level, builds and matches `go run` — both with a
        call-initialised package var (`var p = first()`) and with an
        earlier `x := first()` in main — and `lang_shadow_func` leaves
        KNOWN_FAILURES. Today main's locals are declared in Main's
        declarative part next to the package subprograms, so GNAT
        rejects the second `First` ("conflicts with declaration").
        Loud, pre-existing; found in the round-3 verification
        (2026-12-01, `docs/imperfections.md`).

  - [x] **Calls to a function declared later in the file**
        *Files:* `compiler/internal/emit`, case `lang_forward_call`
        *Verify:* `make conformance CASE=lang_forward_call`
        *Done when:* `func g() int { return h() + 1 }` followed by
        `func h() int` builds and matches `go run` (Go has no
        declaration order for package-level functions), and
        `lang_forward_call` leaves KNOWN_FAILURES. Today the emitter
        writes subprogram bodies in source order with no separate
        specs, so GNAT rejects the call (`"H" is undefined`). Loud,
        pre-existing; found by the verifier (2026-12-01,
        `docs/imperfections.md`).
        *Done (2026-12-01):* when a file has two or more plain
        functions, the emitter declares a spec for each ahead of the
        bodies (`emitForwardSpecs`: in `procedure Main`'s declarative
        part and in a library package body; the `Main_Types` layout
        already had specs in its package spec). The case now also
        covers mutual recursion, a package var initialised by a call
        to a later function, and a later function called from main.
        Methods calling later methods already worked (their specs are
        part of the type's declaration). Regression tests in
        `compiler/internal/emit/forward_test.go`.

- [ ] **Scheduler v2: goroutines that move between workers (ADR-0014)**
      *Files:* `runtime/src/gada-async-*`, `runtime/src/gada-core-memory*`, `runtime/src/gada_core_memory_roots.c`, `compiler/internal/emit`, `benchmarks/goroutines`, `tools/bench_goroutines.py`, `tools/modelcheck`, `runtime/PERF.md`
      *Verify:* every sub-item's command below, then
      `tools/bench_goroutines.py -n 10 --max-ratio 2`
      *Done when:* item 10 of
      [ADR-0014](../docs/adr/0014-scheduler-v2-work-stealing.md) holds.
      The sub-items are the ADR's steps 0 to 7, one PR each, each with
      its numbers against Go in `runtime/PERF.md`. Steps 8 and later
      (experiments to beat Go, specialisation passes) are added here
      when step 6 lands.

  - [x] **Step 0: benchmarks against Go**
        *Files:* `benchmarks/goroutines`, `tools/bench_goroutines.py`, `runtime/PERF.md`
        *Verify:* `tools/bench_goroutines.py -n 10 -o build/bench`
        (exits 0 when every program builds on both sides and prints
        what Go prints), then `benchstat build/bench/go.txt build/bench/gada.txt`
        (`go install golang.org/x/perf/cmd/benchstat@latest`; the
        script's header lists the environment it needs)
        *Done when:* Go's runtime benchmark shapes (`CreateGoroutines`,
        `ChanSync`, `ChanProdCons`, `ChanContended`, `PingPongHog`) and
        `select`, mutex contention, timers and a pipeline exist as
        programs both sides build. The tool writes Go's benchmark text
        format for both sides with wall time, CPU time and peak memory.
        A wake-up latency histogram is printed. `runtime/PERF.md` has a
        run on Linux as well as macOS and explains today's memory per
        parked goroutine from a page map.
        *Done 2026-12-08:* nine programs added (15 in all), and
        `benchmarks/latency/wake` and `benchmarks/memory/parked_hold`
        for the histogram and the page map (`tools/bench_pagemap.py`,
        Linux). `tools/bench/Dockerfile` is the Linux image. The
        scheduler reads `GOMAXPROCS` from the environment, as Go does,
        so `--workers` sets both sides. Numbers are in
        `runtime/PERF.md`, "Scheduler v2, step 0". Not met: the ADR
        asks for a quiet Linux machine, and the Linux run was in a
        virtual machine on a busy host. Open questions from the
        numbers, for steps 3 and 6: `select_fan` and `timers` are 310
        and 176 times slower than Go on Linux with little CPU time
        used, and half of the parked stacks touch more pages than the
        rest.

  - [x] **Step 1: `-O2`, abort restrictions, thread-local barrier**
        *Files:* `runtime/gada_core.gpr`, `runtime/gnat.adc`, `runtime/src/gada-async-thread_local.*`, `runtime/src/gada-async-scheduler.adb`, `compiler/internal/emit/template.gpr.tmpl`, `tools/check_restrictions.sh`, `runtime/tests/context_suite.adb`
        *Verify:* `make test && make conformance && make coverage-gate`
        (`make test` runs `tools/check_restrictions.sh`)
        *Done when:* the runtime and generated programs build at `-O2`
        (the coverage build stays at `-O0`). `No_Abort_Statements` and
        `Max_Asynchronous_Select_Nesting => 0` apply program-wide and
        the binder rejects a unit that violates them. Thread-local
        state is read through an accessor with an assembler barrier,
        and a test fails if a thread-local address is reused across a
        switch. A test parks a goroutine inside an exception handler
        and resumes it on another thread.
        *Done 2026-12-08:* all of the above.
        `Gada.Async.Thread_Local` holds the scheduler's per-thread
        slot; in `context_suite`'s thread-move test it reads the right
        thread on 2,000 of 2,000 moves, where a plain
        `Thread_Local_Storage` variable beside it reads the wrong one
        on all 2,000 at `-O2`. That test already parked inside a
        handler and re-raised after the move, and passes at `-O2`.
        Two things `-O2` broke, both fixed: generated code needs
        `-fno-ipa-pure-const`, or GCC drops the handlers a stack
        overflow must reach (`lang_stack_overflow`); and a memory test
        relied on a store that the optimiser may remove. Numbers in
        `runtime/PERF.md`, "Scheduler v2, step 1".

  - [x] **Step 2: movable goroutines on the existing queue**
        *Files:* `runtime/src/gada-async-scheduler.*`, `runtime/src/gada_core_memory_roots.c`, `runtime/src/gada-core-memory-stacks.adb`, `runtime/tests/{scheduler,context}_suite.adb`
        *Verify:* `make -C runtime test PKG=async.scheduler && make -C runtime test PKG=async.context`
        (on macOS, on Linux amd64 through CI, and on Linux arm64 in a
        container with GNAT, gprbuild, libgc and AUnit)
        *Done when:* ADR-0014 item 1 holds: a goroutine is not bound to
        a worker, a park commits after the switch, a wake-up is claimed
        through one word, and `LockOSThread` pins. A test hook holds
        the `PARKING` window open and the stress test passes.
        *Done 2026-12-08:* a park is a four-state word (empty, parking,
        parked, notified) that the worker commits after the switch; an
        Unpark that comes early is kept and one that comes inside the
        window makes the worker queue the goroutine itself. A finished
        goroutine exits to the worker that last ran it. `Pin` and
        `Unpin` are the runtime side of `LockOSThread` (the Go name is
        not mapped yet). Tests: early Unpark, Unpark inside the held
        window, a forced move to a free worker's thread, a pinned
        goroutine waiting for its own worker, and 8 pairs handing a
        turn over 2,000 times on 4 workers with the window held open
        (about 4,100 of 16,000 wake-ups resume on another thread).
        Changed contract: Unpark of a goroutine that has not run is no
        longer an error. Moving is rare by default: a woken goroutine
        leaves its last worker only after wake-ups have seen that
        worker busy for 10 ms (`Set_Move_Threshold`), because moving freely
        made `worker_pool` ten times slower through contention on the
        channel's protected object; numbers in `runtime/PERF.md`,
        "Scheduler v2, step 2". Linux arm64: the whole test set four
        times in a container (GNAT 14), 411 of 411 each; Linux amd64
        is CI. The first CI run of this step hung: the clock behind
        the move threshold overflowed nine seconds into a process and
        the exception ended each worker silently. Fixed, and a worker
        that raises now ends the program with a message.
        *Review, 2026-12-09* (eight reviewers over steps 0 to 2; none
        found a lost, doubled or premature wake-up): a goroutine in
        the shared queue could starve behind a worker whose inbox was
        refilled at every pop, so every eighth take now goes to the
        shared queue first; the clock stamp at each switch cost 4% of
        a yield and is gone (the queue counts a worker's visits
        instead); `Set_Move_Threshold` saturates; coverage exclusions
        in the scheduler are source markers, not line numbers; tests
        added for a second Unpark being absorbed, for waiting below
        the threshold, for moving after it, and for the starvation.
        Open: `Scheduler_Yield_8W` in `runtime/bench` reads about 65%
        higher than at step 1 while the one-worker yield is unchanged;
        six causes were ruled out (`runtime/PERF.md`). Step 3 rewrites
        the queue that benchmark exercises and must explain or remove
        the difference.

  - [ ] **Step 3: processor records, rings, `Run_Next`, idle protocol**
        *Files:* `runtime/src/gada-async-*`, `tools/modelcheck`
        *Verify:* `tools/bench_goroutines.py -n 10 --workers 1,24 ring short_many pingpong_hog`
        and `make modelcheck` (a target this step adds, around
        `tools/modelcheck`; it does not exist yet)
        *Done when:* ADR-0014 items 2 to 4 hold. `ring` and
        `short_many` lose no more from 24 workers, against one, than
        Go does on the same machine, `pingpong_hog` shows no
        starvation, and the ring and the park and idle protocols pass
        GenMC under `rc11`, `imm` and `arm8`.
        *Owner's decisions, 2026-12-13.* (1) The criterion on workers
        read "no slower with 24 workers than with 1"; Go itself is
        1.6 and 1.7 times slower there, so it is restated against Go
        as above. (2) Filling `Run_Next` wakes an idle worker, against
        the text of ADR-0014 item 3; accepted. (3) 3a to 3e-i merge as
        PR #67; 3e-ii and 3f follow in a PR of their own, and this
        item stays open until they are done.

        Too large for one commit; decomposed 2026-12-13. Each sub-item
        keeps `make test`, `make conformance` and `make coverage-gate`
        green.

    - [x] **3a: atomics with explicit orderings, the ring, `make modelcheck`**
          *Files:* `runtime/src/gada-async-atomics.ads`, `runtime/src/gada-async-run_ring.*`, `runtime/tests/run_ring_suite.*`, `tools/modelcheck/`
          *Verify:* `make -C runtime test PKG=async.run_ring` and `make modelcheck`
          *Done when:* a ring of 256 with owner `Put`/`Get` and
          `Grab` of half for thieves has unit tests, and `make
          modelcheck` builds the ring with GNAT-LLVM and passes GenMC
          under `rc11`, `imm` and `arm8`, and reports both seeded bugs.
          The scheduler does not use the ring yet.
          *Done 2026-12-13.* `Gada.Async.Run_Ring` is generic over its
          capacity: 256 in the runtime, 4 under the checker. With one
          owner and two thieves GenMC explores about 3,300 executions
          per model and finds no error; with the tail published
          `Relaxed`, or read `Relaxed` by the thief, it reports a
          violation under all three. The check runs in one container
          image (`tools/modelcheck/Dockerfile`) and in a CI workflow
          of its own, triggered by changes to the checked files.

    - [x] **3b: sleep words and the idle protocol, model-checked**
          *Files:* `runtime/src/gada_async_futex.c`, `runtime/src/gada-async-futex.*`, `runtime/src/gada-async-idle.*`, `tools/modelcheck/`
          *Verify:* `make -C runtime test PKG=async.idle` and `make modelcheck`
          *Done when:* a worker can sleep on its own word with a
          deadline (futex on Linux, `os_sync_wait_on_address` on
          macOS, a mutex and condition variable elsewhere); the
          searcher and wake-one rules of item 4 live in a package with
          no Ada runtime calls; GenMC shows no execution in which work
          is queued, every worker sleeps and no wake-up is owed; the
          park word of item 1 is checked the same way.
          *Done 2026-12-13, with one gap.* `Gada.Async.Futex`,
          `Locks`, `Park_Word` and `Idle` are in, with a unit suite
          (`PKG=async.idle`), and the scheduler parks through
          `Park_Word`. `make modelcheck` passes all four harnesses
          under the three models in about 20 s and reports every
          planted bug: a relaxed tail on either side of the ring, a
          park committed with a plain store, a lock released without
          a wake-up, and the idle protocol with either of its two
          barriers removed (those two under `rc11` and `imm`; ARMv8
          orders the accesses by itself). *The gap:* the idle harness
          has one worker. With two, which the searcher count and the
          chain of wake-ups need, GenMC does not finish (400 s on ten
          threads, even under sequential consistency). Those two
          rules rest on unit and stress tests. What GenMC needs from
          a harness, learned the slow way, is in
          `tools/modelcheck/README.md`.

    - [x] **3c: processor records; workers run from rings and steal**
          *Files:* `runtime/src/gada-async-scheduler.*`, `runtime/tests/scheduler_suite.*`
          *Verify:* `make -C runtime test` and `make conformance`
          *Done when:* the Local list, the Inboxes, the shared `Items`
          list and the move threshold are gone; `Run_Queue` keeps
          `Init` and `Shutdown` only; a goroutine queued behind a
          worker that computes is taken by an idle worker (the review's
          finding 14, with a test); a pinned goroutine still runs only
          on its worker.
          *Done 2026-12-13.* A goroutine made runnable by another
          goes to that one's ring; by a task that is not a worker, to
          the global queue; a worker looks there first on every 61st
          pick. `Set_Move_Threshold` and the coarse clock are removed.
          New tests: a goroutine behind a busy worker is stolen (fails
          with stealing disabled), 320 goroutines on one worker
          overflow a ring three ways, a pinned goroutine yields in
          place. First numbers in `runtime/PERF.md`: `chan_sync` 55x
          to 2.9x, `ring` 24x to 2.4x, `pingpong_hog` 21x to 2.3x,
          `uneven` 3.2x to 0.4x; `select_fan` worse (13x to 25x)
          until step 6.

    - [x] **3d: `Run_Next` and its limits**
          *Files:* `runtime/src/gada-async-scheduler.*`, `runtime/tests/scheduler_suite.*`
          *Verify:* `make -C runtime test PKG=async.scheduler` and `tools/bench_goroutines.py -n 10 pingpong_hog chan_sync`
          *Done when:* `Unpark` and `Spawn` from a goroutine fill
          `Run_Next`; the 3-pick and 61-pick bounds have tests that
          fail without them; a thief takes `Run_Next` only from a
          processor that has not scheduled since the thief first
          looked.
          *Done 2026-12-13.* The streak test fails with the 3-pick
          bound raised out of reach; with the 61-pick turn removed the
          suite hangs in the tests that wait for a goroutine in the
          global queue. Filling `Run_Next` does wake an idle worker
          when none is searching, which ADR-0014 item 3 said it would
          not: without it nothing is awake to take a goroutine left
          behind a worker that computes (3c's test). The thief's rule
          keeps that from disturbing hand-offs. `chan_sync` is level
          with Go (1.0x, from 2.9x in 3c), `pingpong_hog` 1.6x, `ring`
          1.7x; `runtime/PERF.md` has the table.

    - [ ] **3e: timers on processors, sleep with a deadline**
          *Files:* `runtime/src/gada-std-time.*`, `runtime/src/gada-async-scheduler.*`
          *Verify:* `make -C runtime test PKG=stdlib.time` and `tools/bench_goroutines.py -n 10 timers`
          *Done when:* both parts below are done. Split 2026-12-13:
          the first part removes the cost that mattered and is small;
          the second moves the timer queue into the scheduler.

      - [x] **3e-i: `time.Sleep` parks the goroutine**
            *Files:* `runtime/src/gada-std-time.*`, `runtime/tests/stdlib/time_suite.*`
            *Verify:* `make -C runtime test PKG=stdlib.time`
            *Done when:* `time.Sleep` in a goroutine parks it on the
            timer queue and its worker runs other goroutines
            meanwhile, with a test for that on one worker.
            *Done 2026-12-13.* The queue node is on the sleeper's own
            stack, so a sleep allocates nothing. `timers` (2,000
            goroutines, 20 naps of 1 ms each) went from 53x Go's time
            to 4.4x.

      - [ ] **3e-ii: timers in the scheduler**
            *Files:* `runtime/src/gada-async-scheduler.*`, `runtime/src/gada-std-time.*`
            *Verify:* `make -C runtime test PKG=stdlib.time` and `tools/bench_goroutines.py -n 10 --max-ratio 2 timers`
            *Done when:* a worker with nothing to run sleeps until the
            earliest timer of its processor and fires it itself; the
            timer-service task is gone or serves only tasks that are
            not goroutines; `timers` is within twice Go's time.

    - [ ] **3f: numbers, tuning, and the open `Yield_8W` question**
          *Files:* `runtime/PERF.md`, `docs/adr/0014-scheduler-v2-work-stealing.md`, `docs/index.md`
          *Verify:* `tools/bench_goroutines.py -n 10 --workers 1,24 ring short_many pingpong_hog`
          *Done when:* step 3's "Done when" holds, the numbers and the
          tuned values are in `runtime/PERF.md` (macOS and Linux), and
          the `Scheduler_Yield_8W` difference is explained or gone.
          *Status 2026-12-13, not done.* Ten-run macOS numbers are in
          `runtime/PERF.md`: nine of fifteen programs within twice
          Go's time. Still owed: (1) Linux numbers (the benchmark
          image must be rebuilt); (2) the worker criterion, as
          restated against Go, is met by `ring` (1.5 times slower with
          24 workers, Go 1.6) and not by `short_many` (2.3 times, Go
          1.7): its workers wake for one goroutine and sleep again
          through the kernel, which the short spin of ADR-0014 step 8
          addresses; (3) `Scheduler_Yield_8W`
          still reads no better than the one-worker yield and is not
          explained; (4) no tuning of the three constants (3, 61, 4
          steal rounds) has been done beyond Go's values.

  - [ ] **Step 4: main as a goroutine**
        *Files:* `runtime/src/gada-async-scheduler.*`, `compiler/internal/emit`
        *Verify:* `make conformance` and `! grep -rn Main_Block compiler/internal/emit`
        *Done when:* ADR-0014 item 5 holds and the conformance counts
        do not change.

  - [ ] **Step 5: stacks and goroutine reuse**
        *Files:* `runtime/src/gada-async-context.*`, `runtime/src/gada-core-memory-stacks.*`
        *Verify:* `tools/bench_goroutines.py -n 10 --max-ratio 2 create` and `make conformance CASE=lang_stack_overflow`
        *Done when:* ADR-0014 item 7 holds: spawn takes at most twice
        Go's `CreateGoroutines`, an overflow raises `Storage_Error` on
        every target, and memory per parked goroutine is reported.

  - [ ] **Step 6: channels, `select` and `sync` without protected objects**
        *Files:* `runtime/src/gada-async-channels*`, `runtime/src/gada-std-sync*`
        *Verify:* `tools/bench_goroutines.py -n 10 --max-ratio 2`
        *Done when:* ADR-0014 item 6 holds, a blocked operation
        allocates nothing, and item 10 (the bar) holds.

  - [ ] **Step 7: cooperative preemption**
        *Files:* `compiler/internal/emit`, `runtime/src/gada-async-scheduler.*`, new case `lang_preempt_loop`
        *Verify:* `make conformance CASE=lang_preempt_loop`
        *Done when:* ADR-0014 item 8 holds: a goroutine in `for {}`
        does not stop the others, and the cost of the check on
        `cpu_baseline` is in `runtime/PERF.md`.

- [ ] **Exit sweep: no phase-deferral diagnostics remain**
      *Files:* `compiler/internal/**`, `docs/imperfections.md`
      *Verify:* the phase exit criterion above.
      *Done when:* every remaining unsupported construct has a
      diagnostic that names the construct and links an open roadmap item
      or an `imperfections.md` entry — never a completed phase — and
      `tests/conformance/KNOWN_FAILURES` has no `lang:` lines.
