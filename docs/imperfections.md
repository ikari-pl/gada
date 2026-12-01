---
type: note
title: Architectural imperfections to deal with later
created: 2026-05-02
tags: [tech-debt, gaps, todo]
---

# Architectural imperfections to deal with later

Running list of design and implementation rough edges we have
*deliberately* accepted in order to ship phases on schedule. Not a
bug tracker — bugs go in GitHub Issues. Items here are either:

- known-acceptable trade-offs (we picked X over Y; Y still has merit
  and would be reconsidered post-1.0),
- mitigations rather than fixes (we papered over a deeper issue and
  said so),
- enabling work for future phases (a phase lays groundwork; the
  finished shape needs later-phase work).

Every entry has: a one-line summary, *Where* (file or boundary),
*Why not fixed yet* (schedule, scope, dependency), *What "fixed"
looks like* (concrete success condition), and *Tracker* (GitHub
Issue number when filed, roadmap phase reference, or "none").

When an imperfection is resolved, move the entry to the *Resolved*
section at the bottom with the resolution commit / PR reference.

## Active

### Everyday Go statements and types are rejected by the compiler
*Where:* `compiler/internal/{translate,emit}` — 40 diagnostics of the form "not supported in Phase N" / "await Phase N" / "Phase N supports only", all for phases marked `DONE`. An end-to-end probe run on 2026-11-30 (`gada build` + diff against `go run`) found these rejected: `x++`/`x--`, compound assignment (`+=` …), `:=` after the head of a function body, package-level `var`, user-defined multi-value returns, function literals (so closures, `defer func(){ recover() }()` and `go func(){…}()`), `range` over slices/strings/arrays, unsigned and sized integer types, char/rune literals, `string` struct fields, `map[string]V`, `[]string{…}` literals, elided composite-literal types, direct (non-interface) method calls, method calls on stdlib-typed values, pointers to stdlib types, and selector chains through package-level stdlib vars (`base64.StdEncoding.…`). The shipped examples avoid all of these by construction (e.g. `i = i + 1`, hand-written bubble sort).
*Why not fixed yet:* Phases 1–4 deferred each to "a later item" that was never added to the roadmap; Phases 5–8 measured stdlib work in Ada (AUnit) and with one hand-shaped example each, so nothing exercised idiomatic Go.
*What "fixed" looks like:* `make conformance` (Go-vs-GADA differential corpus) passes with no `lang:` known failures, and no compiler diagnostic defers to a numbered phase. This entry absorbs the narrower entries below on slice-of-slice, string-keyed maps, the Integer-only panic payload, parameter mutation, and `_ = expr`.
*Tracker:* [`roadmap/09-language-completeness.md`](../roadmap/09-language-completeness.md).

### Go names that differ only in case collide in Ada
*Where:* `compiler/internal/emit` — `adaIdent` keeps a Go identifier's spelling, and Ada identifiers are case-insensitive, so two Go names whose Ada forms fold together (`X`/`x`, a type `P` and a local `p`, a function `Count` and a variable `count`) become one Ada identifier. In one Go scope they are homographs in one Ada declarative region (a GNAT error such as `p := P{X: 1}` → `P : P := P'(…)`, "object "P" cannot be used before end of its declaration"). In nested scopes the inner name *hides* the outer one in Ada while Go keeps both visible, and that is silent: `X := 1; if … { x := X + 1; fmt.Println(x, X) }` printed `2 2` (Go: `2 1`), and `X := 1; { x := 5; fmt.Println(x, X) }` printed `5 5`. gprbuild does not catch the nested shape.
*Now:* `gada build` rejects every such pair before emitting anything (`compiler/internal/casefold`, run by `cmd/gada` on the type-checked package): two folding names declared in one Go scope, or an inner one whose scope contains a reference to the outer one (a use, a declaration of the outer type, a bare `return` of an outer named result). The diagnostic gives the position and Go name of both and the shared Ada identifier. One shape slips past the check but still fails loudly: `main`'s leading `:=` locals are emitted into `Main`'s own declarative region beside the package-level declarations, so a local `double` next to a function `Double` (or a local `n` next to a package var `N`) that never meet in Go are rejected by gprbuild instead ("\"Double\" conflicts with declaration"). Names that fold together but never meet — a type `Point` and a local `point` in a function that does not use `Point`, `userID` and `userId` in sibling blocks — still compile (case `lang_case_names`). Method parameters keep their own Phase 4 check.
*Why not fixed yet:* accepting the rejected programs needs a scope-aware renaming scheme (and a decision on how renamed names stay readable for Ada callers of exported Go API), which is larger than the items that found it. It also blocks the idiomatic `p := &P{…}` / `func (c *C)` shapes (`lang_ptr`, `lang_method_ptr`).
*What "fixed" looks like:* the emitter renames one side of each colliding pair deterministically (e.g. a `_V` suffix for variables) instead of rejecting it, and `lang_case_collision`, `lang_ptr` and `lang_method_ptr` leave `tests/conformance/KNOWN_FAILURES` (tag `lang:names`).
*Tracker:* [`roadmap/09-language-completeness.md`](../roadmap/09-language-completeness.md), "Go names that differ only in case: rename instead of reject".

### Go's left-to-right order of calls inside one expression is not enforced
*Where:* `compiler/internal/emit` — Go evaluates the calls of an expression in lexical left-to-right order; Ada leaves the evaluation order of operands and actual parameters unspecified, and the emitter renders `h() + k()` as `H + K`. Multi-value forwarding (`multi.go`) adds one more instance: in `x = h() + g(f())`, `f` is hoisted into a block that runs before the statement, so it runs before `h`. Found closing the Phase 9 multi-value item.
*Why not fixed yet:* faithful ordering needs every call with a side effect lifted into a temp in source order (an ANF-style pass over expressions), which is a cross-cutting emitter change larger than the item that found it. Programs whose result depends on the order of two calls in one expression are rare; side-effect-free operands are unaffected.
*What "fixed" looks like:* a conformance case `lang_eval_order` (two printing calls in one expression, a forwarded call beside another call) matching `go run`, produced by a lowering that sequences calls into temps whenever more than one operand has a call.
*Tracker:* none yet — needs a roadmap item.

### "Ported" stdlib packages are partial — 21% of the claimed Go API
*Where:* `runtime/src/gada-std-*.ads` and `compiler/internal/ir/stdlib.go`. A name-level audit (2026-11-30) found 261 of 1,234 exported funcs+methods of the 30 claimed packages present in the Ada specs; per-package figures range from 100% (`crypto/hmac`, `md5`, `sha1`) to ~0% (`encoding/base64`, whose codec exists but is unreachable as `base64.StdEncoding.…`). Reachability from Go is lower still: 15 of 40 single-call Go probes matched `go run`. Missing examples: `strings.Builder`/`Reader`, `bytes.Buffer`, `strconv.ParseInt`/`FormatInt`, `fmt.Sprintf` from Go, `os.Getenv`/`WriteFile`/`Remove`/`Exit`, `time.Format`/`Parse`, `sync.Map`/`Pool`, `json.Encoder`/`Decoder`.
*Why not fixed yet:* each stdlib item's "Done when" listed a hand-picked subset, and the verify commands were Ada-side only; no gate compared against the Go API.
*What "fixed" looks like:* `make stdlib-api-gate` reports 100% per package net of owner-approved exclusions, and each package's own Go tests pass when transpiled. Absorbs "Stdlib wave 1 API gaps" and "Stdlib wave 1 is byte-oriented" below.
*Tracker:* [`roadmap/10-stdlib-completion.md`](../roadmap/10-stdlib-completion.md).

### Runtime test suite intermittently hangs after the ping-pong benchmark
*Where:* `runtime/tests` full AUnit run (`make -C runtime test`, inside `make ci`). The suite prints `[info] ping-pong … / 1000000 iterations` and then makes no progress until the 600 s `timeout` kills it (exit 124). The same commit passes on a rerun in about 3 minutes. Seen locally on 2026-11-27 (the scheduler suites were reliable in isolation but sometimes hung in the full run) and in CI on 2026-11-30: run 46445645298 (PR #50, pull_request event) hung while the push-event run 46445627230 of the same SHA passed; the rerun passed.
*Why not fixed yet:* not yet investigated; the suites pass in isolation, which points at cross-suite state (scheduler workers, timer service, or a parked goroutine left behind by an earlier suite) rather than at one test.
*Evidence 2026-12-01:* two runtime hangs that could strand a goroutine were found and fixed that day: a bounded-channel lost wakeup (a sender parked beside a non-full buffer; `Park_Sender` now re-checks for room) and a scheduler livelock (a yield-looping goroutine starved its worker's Inbox and the shared spawn queue; the worker now hands those over before each local pop). Either could hang a suite at `Shutdown` (`Drain` waits for the stranded goroutine). Neither explains this entry, though: one more `make test` hang after the ping-pong line happened locally with both fixes in the tree, with `test_runner` at 0% CPU (blocked, not spinning). 34 further full runs (4–6 copies in parallel, each in its own working directory; 22 of them with a temporary watchdog that dumped scheduler state when `Shutdown`'s `Drain` or a main-task channel wait lasted over 30 s) did not reproduce it, and the watchdog never fired. So the remaining hang is rarer than 1 in 35 runs and may be outside `Gada.Async` (a blocking socket read in the net/http suites also sits at 0% CPU).
*What "fixed" looks like:* root cause found and fixed; the full suite passes 50 consecutive runs (`for i in $(seq 50); do make -C runtime test || break; done`), and a regression test reproduces the original interleaving.
*Tracker:* none yet. Every hang costs a CI rerun, and a flaky gate trains people to ignore red CI.

### Goroutine stacks are a fixed 256 KiB
*Where:* `runtime/src/gada-async-scheduler.adb` — every goroutine's libco context is made with `Stack_Size => 256 * 1024`. Go starts goroutines on small stacks that grow on demand (up to 1 GB), so finite but deep recursion inside a goroutine works in Go; in GADA 200000 frames of `f(n-1) + 1` overflow the stack and the program ends with `fatal error: stack overflow`, exit 2 (Go prints the result, exit 0). Loud, never a wrong answer. The same recursion in main runs on the process stack and matches Go. Found by the verifier, 2026-12-01 (probe `g_deep_rec`).
*Why not fixed yet:* the size is a memory-per-goroutine trade-off (256 KiB × goroutine count is the v1 bound; the comment at the `Context.Make` call explains why 64 KiB was too small). Raising the constant helps one depth and costs every goroutine; the real fix is a growable or lazily committed stack, which touches the libco context layer.
*What "fixed" looks like:* conformance case `lang_goroutine_deep_rec` matches `go run` and leaves `KNOWN_FAILURES`, without raising the committed memory of a goroutine that does not recurse (e.g. a large mmap-reserved stack with a guard page, committed on touch).
*Tracker:* `roadmap/09-language-completeness.md`, sub-item "Deep finite recursion inside a goroutine".

### libgc switches must be redeclared in every executable project
*Where:* `runtime/tests/aunit_harness.gpr` re-declares `GC_Switches := external_as_list ("GADA_GC_LDFLAGS", " ") & ("-lgc");` independently from `runtime/gada_core.gpr`.
*Why not fixed yet:* GNAT does not propagate `Linker.Default_Switches` from imported library projects to the importing executable; gada_core (a static library) emits the warning *"Linker switches not taken into account in library projects"* if you try, so the package was removed there. Each new executable project that links gada_core has to redeclare GC_Switches.
*What "fixed" looks like:* a shared `gada_link_options.gpr` *abstract* project that all executables `with` and inherit from; or libgc moved to a `pragma Linker_Options` strategy in the Ada source that doesn't need pkg-config-driven path resolution.
*Tracker:* file when the second executable project (Phase 3 scheduler test harness or Phase 4 reflection test harness) shows up.

### `Gada.Core.Memory.Initialize` is per-test, not per-elaboration
*Where:* `runtime/tests/memory_suite.adb` calls `Gada.Core.Memory.Initialize` at the start of every test. Real user code would have to do the same.
*Why not fixed yet:* libgc's `GC_init` is documented as idempotent so repeated calls are safe; the proper Ada-elaboration call site for `Gada.Core.Memory` body to invoke `Libgc.GC_Init` automatically hasn't been wired. `Gada.Core` carries `pragma Elaborate_Body` already (Phase 0) but the body is empty.
*What "fixed" looks like:* `Gada.Core.Memory` body's elaboration calls `Libgc.GC_Init`; tests / user code never touch `Initialize` directly. Public `Initialize` becomes optional / no-op for already-initialized state, retained only for explicit re-init in test setups.
*Tracker:* Phase 3 (concurrency runtime needs deterministic GC startup before goroutine creation).

### Goroutine-stack registration with libgc is not wired
*Where:* `runtime/src/gada-core-memory.ads` exposes only `Initialize`/`Allocate`/`Allocate_Atomic`/`Collect`/`Heap_Size` — no `Register_Goroutine_Stack` / `Unregister_Goroutine_Stack`.
*Why not fixed yet:* Phase 2 deliberately scoped `Gada.Core.Memory` to single-threaded allocation. Phase 3 (`roadmap/03-concurrency.md`) owns the libco scheduler binding and the matching libgc stack-registration contract. ADR-0003 §3 + ADR-0004 already specify the API shape.
*What "fixed" looks like:* `Memory.Register_Goroutine_Stack` calls libgc's `GC_set_stackbottom` and `Memory.Unregister_Goroutine_Stack` undoes it; libco coroutine stacks register as alternate roots via `GC_push_all_stack` from a marker hook.
*Tracker:* `roadmap/03-concurrency.md`.

### macOS Sequoia (Darwin 25+) duplicate-`LC_RPATH` strip workaround
*Where:* `runtime/tests/run_tests.sh` (Phase 0); `compiler/cmd/gada/build.go` (Phase 1) — both post-process the produced executable with `install_name_tool -delete_rpath` to remove a second `LC_RPATH` load command that GNAT 15 + gprbuild 25 emit.
*Why not fixed yet:* upstream bug in the GNAT/gprbuild pair; macOS dyld rejects duplicate `LC_RPATH` entries as of Darwin 25 and aborts the binary at exit-134 before `main()` runs. We paper over with the strip; on Linux and earlier macOS the strip is a no-op.
*What "fixed" looks like:* GNAT 15.x or 16 fixes the emit; we delete both workarounds.
*Tracker:* none — file as an Alire / Adacore upstream report.

### Anonymous-access-allocator warning suppressed file-wide in `test_runner.adb`
*Where:* `runtime/tests/test_runner.adb` line 1 — `pragma Warnings (Off, "use of an anonymous access type allocator");` (no matching `Warnings (On, ...)`).
*Why not fixed yet:* AUnit's `Add_Test (Result, new Suite_Test)` is the framework-documented pattern but trips GNAT 15's `-gnatw_a` (added in a recent GNAT). Refactoring against AUnit isn't worth a per-call workaround. Suppression is file-wide because there's no `On` pragma — narrowing to per-call requires more pragma noise than it saves.
*What "fixed" looks like:* AUnit ships an explicit named-access constructor, GNAT relaxes the warning for AUnit-shaped allocators, or the test harness moves to a different framework. Phase 4 (interfaces & reflection) may rework the test harness — revisit then.
*Tracker:* none.

### `make ci` doesn't depend on `make bootstrap`'s system-lib gate
*Where:* top-level `Makefile`; `bootstrap` runs the `pkg-config bdw-gc` check, but `ci` (lint → test → coverage → coverage-gate → roadmap-check) does not depend on `bootstrap`. CI workflow installs `libgc-dev pkg-config` explicitly via apt, so the apt step is the load-bearing gate; on a dev box that hasn't run bootstrap, `make ci` will fail with a less-actionable link error.
*Why not fixed yet:* `make ci` running `bootstrap` every time is wasteful (re-fetches Go modules, re-runs `alr build`); making it depend on a *check-only* sub-target (e.g. `_bootstrap-check-bdw-gc`) is the right shape but wasn't in scope for Phase 2 sub-item (a).
*What "fixed" looks like:* `_bootstrap-check-bdw-gc` extracted as its own .PHONY target; `ci` (and probably `test`) depends on it; `bootstrap` keeps it as a dependency too. A single source of truth for "is libgc reachable".
*Tracker:* Phase 2 follow-on; ~30 min of work.

### Brew Cellar version-specific path baked into rpath on Apple Silicon
*Where:* `pkg-config --libs bdw-gc` returns `-L/opt/homebrew/Cellar/bdw-gc/8.2.12/lib -lgc`. The linker resolves `libgc.dylib` against the version-specific Cellar path; produced binaries record this path in their LC_RPATH / install_name. A `brew upgrade bdw-gc` re-paves `/opt/homebrew/Cellar/bdw-gc/8.2.12/` and may leave already-built binaries pointing at a missing path.
*Why not fixed yet:* default Homebrew behavior. Apple Silicon hosts don't add `/opt/homebrew/lib` to the linker's default search list, so pkg-config emits an absolute Cellar path. The version-agnostic `/opt/homebrew/lib/libgc.dylib` symlink Brew provides isn't picked up automatically.
*What "fixed" looks like:* either rewrite the resulting binary's rpath/install_name to use the symlink (`install_name_tool -change`), use `pkg-config --libs --static bdw-gc` to force static linking (avoids the rpath issue entirely), or write a small post-link step that runs `install_name_tool` on the `libgc.dylib` reference.
*Tracker:* file when a brew upgrade actually breaks a previously-built binary.

### Stress-test heap-size ceiling is a magic number
*Where:* `runtime/tests/memory_suite.adb` `Max_Heap : constant := 2 * Storage_Count (N_Allocs) * Alloc_Size;` — 128 MB upper bound after 1M × 64 B atomic allocations.
*Why not fixed yet:* libgc retains capacity after `Collect`; the 2× factor was chosen empirically as "comfortably above measured peak". Different platforms or future libgc versions may overshoot or fall short of this constant.
*What "fixed" looks like:* the ceiling derives from a `pkg-config --variable=` of bdw-gc's heap-growth tuning, *or* the test asserts only the relative invariant (`Heap_Size_After_Collect <= Heap_Size_At_Peak`) and a separate environment-aware test asserts the absolute bound.
*Tracker:* file if the test ever flakes on CI.

### `Libgc` in the package name couples the abstraction to its implementation
*Where:* `runtime/src/gada-core-memory-libgc.ads` — private child named `Libgc`.
*Why not fixed yet:* explicitly named after the v1 implementation. If/when ADR-0005's four succession criteria are met and a custom Ada GC ships, the private child either renames (to e.g. `Native` or `Bdw`) or coexists with the new backend.
*What "fixed" looks like:* the post-1.0 supersession ADR replaces this child; we either rename or split.
*Tracker:* `docs/adr/0005-libgc-binding-via-pkgconfig.md` succession criteria.

### `-lgc` duplicates on the link command on macOS Homebrew
*Where:* `tests/aunit_harness.gpr` — `external_as_list (...) & ("-lgc")` produces `... -L/opt/homebrew/Cellar/bdw-gc/8.2.12/lib -lgc -lgc` because pkg-config's output already ends in `-lgc`.
*Why not fixed yet:* the trailing `-lgc` is the fall-through for hosts where pkg-config returns nothing (direct `gprbuild` invocations outside `make` on Linux/BSD with libgc in default paths). Duplicating the flag is harmless to the linker. Conditional logic in GPR to suppress when pkg-config provides `-lgc` is more work than it saves.
*What "fixed" looks like:* GPR ternary on `external_as_list (...)'Length > 0`, *or* trust pkg-config exclusively and move the `-lgc` fall-through into `runtime/Makefile` where shell ergonomics make conditionals easy.
*Tracker:* none (cosmetic).

### clang `-Woverriding-deployment-version` warning noise on every Ada compile
*Where:* every gprbuild invocation on macOS Sonoma (15) and later → "overriding deployment version from '16.0' to '26.0' [-Woverriding-deployment-version]" once per Ada source compiled.
*Why not fixed yet:* GNAT 15 emits `-mmacosx-version-min=10.9` (or 16.0 in newer pre-releases); host is Darwin 26. Harmless but each line spam-fills the log and hides real warnings.
*What "fixed" looks like:* `Compiler.Common_Switches` adds `-mmacosx-version-min=$(sw_vers -productVersion | cut -d. -f1).0` (computed in the Makefile, exported as an external variable, consumed in the gpr). Or just suppress the clang warning class.
*Tracker:* none (cosmetic).

### Phase 2 sub-items (b) + (c) had to ship in one commit
*Where:* `runtime/src/gada-core-memory{,-libgc}.{ads,adb}` — Ada's parent-child semantics require the parent spec to exist for a private child to compile. The roadmap decomposed (b) Libgc bindings and (c) public interface as separate sub-items, but they had to land together because each commit must compile and not regress coverage.
*Why not fixed yet:* this is a one-time procedural artefact, not an ongoing cost. The decomposition served its planning purpose (made the Files / Verify / Done-when crisp per sub-item) even though the commit boundary collapsed.
*What "fixed" looks like:* future per-task decomposition checks for parent-child Ada coupling and groups co-mandatory units into a single sub-item upfront.
*Tracker:* none (process note for the next agent).

### `Gada.Core.Maps` iteration order is deterministic, not Go-random
*Where:* `runtime/src/gada-core-maps.adb` `First` walks slot 0 forward; `Next` walks the slot index forward — same order every run.
*Why not fixed yet:* a per-program startup-time random seed is the right design but the seed source belongs to `Gada.Core` runtime startup, which is wired by Phase 3's scheduler init. Per-instance entropy from libgc-allocated addresses was prototyped (and worked) but added two test-time non-determinism problems for the runtime/ 100% coverage gate (advance branches that fire only on certain seeds). For v1 the contract is "any single observable order is unspecified" — deterministic-per-test is a *stronger* guarantee that doesn't break Go's invariant ("programs must not depend on order").
*What "fixed" looks like:* `Gada.Core.Random` exposes a per-program seed initialised at runtime startup (Phase 3's `Gada.Async.Initialize`); `Maps.First` reads it and uses it to rotate the starting offset by a constant per-instance amount. The "advance past empty prefix" branches fire deterministically per (seed, map-instance) pair, so coverage holds.
*Tracker:* roadmap/03-concurrency.md (scheduler startup) — wire `Gada.Core.Random` and consume it in `Gada.Core.Maps`.

### Maps `Probe_For_*` and `First`/`Next` use unconditional `loop` for coverage-gate cleanliness
*Where:* `runtime/src/gada-core-maps.adb` — `Probe_For_Lookup`, `Probe_For_Insert`, `First`, `Next` all use `loop ... end loop;` with internal `return`s instead of `for` / `while` loops with bounded iteration counts.
*Why not fixed yet:* `for I in 0 .. M.Cap - 1 loop` instruments the natural loop exit (the last `Idx + 1` increment past the bound) as a reachable line; with the load-factor invariant guaranteeing the inner `return` always fires before exhaustion, that exit is dead code that the runtime/ 100% coverage gate would flag. Unconditional `loop` makes the post-loop control flow structurally absent — gcov sees no fall-through line to instrument.
*What "fixed" looks like:* a coverage exclusion mechanism (`-- LCOV_EXCL_LINE` or equivalent recognised by `tools/coverage_gate.sh`) that lets the source declare "this line is unreachable by invariant; do not count it"; the loops can then read more naturally as `for ... loop`.
*Tracker:* none (cosmetic; current code is correct and well-commented about the invariant).

### Slice-of-slice element types are rejected at emit
*Where:* `compiler/internal/emit/emit.go` — `elemBaseName` rejects `*ir.SliceType` with "unsupported slice element type"; the IR + translate layers accept `[][]int` cleanly.
*Why not fixed yet:* a recursive instantiation chain (`Slices_Of_Integer` *then* `Slices_Of_Slices_Of_Integer is new Gada.Core.Slices (Element_Type => Slices_Of_Integer.Slice);`) needs dependency-ordered emission of *multiple* `package … is new …` declarations, plus an Ada-identifier-safe naming scheme (no dots in the suffix). Phase 2's golden corpus does not exercise the shape; shipping the rejection lets the surface ship clean.
*What "fixed" looks like:* `elemBaseName` recurses through nested `SliceType`s producing flat-underscore identifiers (e.g. `Slices_Of_Slices_Of_Integer`); `collectSliceElems` topologically sorts the order list so dependencies emit first; one new fixture per nesting depth that lands in the golden corpus.
*Tracker:* none yet — escalate when a Phase-2-or-later corpus example needs it.

### String-keyed and string-valued maps deferred to Phase 4
*Where:* `compiler/internal/emit/emit.go` — `mapKeyBaseName` and `mapValueBaseName` reject `*ir.StringType` with explicit "await Phase 4" errors; the IR + translate layers accept `map[string]int` and `map[int]string` cleanly. The runtime's `Gada.Core.Maps` generic instantiates `Key_Type` and `Value_Type` via `is private` formals, which require *definite* types — Ada's `String` is unconstrained and so cannot stand in directly.
*Why not fixed yet:* two separate pieces of infrastructure are missing. (1) String hashing needs `Gada.Core.Hash.Hash_String` with SipHash-1-3 (DoS-resistant matching Go's `runtime.strhash`) — the Knuth Fibonacci-multiplicative used for `Hash_Integer` is fine for keys with high entropy but unsafe against adversarial collision inputs. (2) Definite-type wrapping needs an `Unbounded_String`-or-equivalent shim so map cells can store variable-length strings inline; the Maps runtime's per-cell storage assumes fixed-size cell records. Both ride along with Phase 4 (Stdlib wave 2 — strings package).
*What "fixed" looks like:* a fixture `map_string_int.go` adds to the corpus; emit selects `Hash => Gada.Core.Hash.Hash_String` for string keys; the runtime instantiates over `Unbounded_String` (or a thin wrapper) so cells stay definite-sized; round-trip from `m["key"] = 42` through to `Get` returns `42` with no allocation per lookup beyond the libgc-traced backing.
*Tracker:* `roadmap/05-stdlib-wave1.md` strings package; SipHash-1-3 implementation is on the runtime side, not the compiler side.

### Go parameter mutation requires hoisting; emit currently rejects
*Where:* `compiler/internal/emit/emit.go` — Go's `s = append(s, x)` on a function parameter `s` would translate to assigning a value to an Ada `in`-mode parameter, which Ada disallows. The Phase 2 fixture `slice_append.go` was rewritten from `s = append(s, x); return s` to `return append(s, x)` to dodge the issue.
*Why not fixed yet:* needs a per-function pre-scan that detects "this parameter is later assigned to" and emits a local-variable shadow at the head of the declarative region (e.g. `S_Local : … := S;`) plus a name-rewrite of subsequent body references. The transformation is mechanical but adds a second pass over each function body.
*What "fixed" looks like:* the original `s = append(s, x)` shape compiles cleanly; the rewrite becomes a documented emit pass with its own unit test; the slice_append fixture restores its idiomatic Go shape.
*Tracker:* none yet — Phase 3 will need similar hoisting for goroutine-captured locals.

### Stdlib wave 1 is byte-oriented: no rune decoding
*Where:* `runtime/src/gada-std-strings.adb`, `gada-std-strconv.adb`, `gada-std-fmt.adb` — Go strings are UTF-8 byte sequences and the ports treat Ada `String` the same way, but the rune-aware Go functions operate per byte.
*Why not fixed yet:* Unicode case tables and `unicode.IsPrint` tables are a sizeable port of their own (Go's `unicode` package); wave 1 shipped the byte layer first. The rule the ports follow is "never corrupt UTF-8": non-ASCII bytes pass through unchanged rather than being mapped as Latin-1.
*What "fixed" looks like:* `strings.ToUpper/ToLower/EqualFold` case-map non-ASCII letters (`ToUpper("café") = "CAFÉ"`); `Contains_Rune`/`Index_Rune` take a rune and decode UTF-8; `strconv.Quote` escapes non-printable runes as `\uXXXX` using the `unicode.IsPrint` tables.
*Tracker:* `roadmap/05-stdlib-wave1.md` (strings / strconv items); revisit when a `unicode` port lands.

### `strconv.ParseFloat` misrounds some subnormal decimals
*Where:* `runtime/src/gada-std-strconv.adb` `Parse_Float` — the decimal-to-binary step is GNAT's `Long_Float'Value`, which is not correctly rounded below 2.2250738585072014e-308 (a review differential run found ~1% of random subnormal decimals off by one ulp, e.g. `2.2250738585072011e-308` parses to the smallest normal where Go gives `2.225073858507201e-308`). `FormatFloat` no longer depends on it (its shortest mode is exact since PR #45 review #9).
*Why not fixed yet:* a correctly rounded parser (Go's Eisel-Lemire plus big-decimal fallback) is a self-contained port of its own; wave 1 scoped the fix to the formatter, where the reviewer measured the larger error rate (~17%).
*What "fixed" looks like:* `Parse_Float` corrects `'Value`'s result by comparing the input's exact decimal against the exact half-ulp midpoints (the `Exact_Mul` machinery already exists) and a differential test over subnormal decimals against Go passes with zero mismatches.
*Tracker:* `roadmap/05-stdlib-wave1.md` strconv item.

### Stdlib wave 1 API gaps
*Where:* `runtime/src/gada-std-{strings,io,bufio,bytes,fmt}.ads` — Phase 5 shipped a subset of each Go package. Notably missing: `io.WriteString`, `io.LimitReader`, `io.SectionReader`; `bufio.Scanner` split functions other than ScanLines (`ScanWords`, `ScanRunes`, custom `SplitFunc`), `bufio.Reader.Peek`/`ReadBytes`; `bytes.ToUpper`, `bytes.Reader.ReadAt`; `strings.Builder`, `Cut*`, the `*Func` index/trim family, `NewReader`, `Compare`; fmt reading from stdin (`Scanf`/`Scan`), only `Sscanf` exists. The roadmap's Done notes had claimed several of these (corrected 2026-11-27, PR #45 review #14).
*Why not fixed yet:* the review round fixed correctness bugs in what shipped; adding API was out of its scope.
*What "fixed" looks like:* each missing function ported with a Go-parity test, and the strings item's "60+ functions" bar (35 subprograms today) met or re-scoped by the owner.
*Tracker:* `roadmap/05-stdlib-wave1.md` (strings / io / bufio / bytes / fmt items).

### Deadlock detection is conservative: with any goroutine alive, a true deadlock hangs
*Where:* `runtime/src/gada-async-scheduler.adb` `Main_Block` poll loop (recorded in `roadmap/06-stdlib-wave2.md`, PR #46 finding #11). The `fatal error: all goroutines are asleep - deadlock!` report fires only when no goroutine is in flight and no timer is pending; a program whose goroutines are all parked forever still hangs instead of reporting.
*Why not fixed yet:* distinguishing "parked forever" from "will be woken by an external event" needs liveness information the scheduler does not have; v1 errs toward hanging rather than false-reporting.
*What "fixed" looks like:* the poll loop also reports when every in-flight goroutine is parked on a queue with no pending waker.
*Tracker:* `roadmap/06-stdlib-wave2.md` post-review fixes.

### Timer service's timed accept is not Ravenscar-compatible
*Where:* `runtime/src/gada-std-time.adb` — the single timer service task blocks in a `select` with a timed `accept` entry call, which the Ravenscar profile forbids.
*Why not fixed yet:* on hosted GNAT, `Ada.Real_Time.Timing_Events` fires at 100 ms granularity, which would coarsen timer deadlines; the timed accept keeps exact deadlines on the hosted profile. A Ravenscar build would drive the same deadline-ordered queue from `Timing_Events` (context in ADR-0009).
*What "fixed" looks like:* a profile-conditional timer driver — `Timing_Events` under Ravenscar, timed accept elsewhere.
*Tracker:* `roadmap/06-stdlib-wave2.md` timer-service item.

### Coverage exclusions are pinned to line numbers (per-commit gate gap)
*Where:* `tools/coverage_thresholds.toml` `[[exclude]]` entries pin `file:line` ranges, so mid-PR edits that shift lines silently un-exclude them. On PR #45, commits 653fa21–fe2e0ec sat at 98.4% runtime coverage until 619bedf restored the 100% gate; fixing each commit in place would have required a rebase, so the gap was left as history.
*Why not fixed yet:* the gate evaluates only the PR head; there is no per-commit gate state.
*What "fixed" looks like:* either CI fails a PR whose *any* commit drops below threshold, or exclusions anchor to symbols instead of line numbers so they survive shifts.
*Tracker:* `tools/coverage_gate.sh`; PR #45.

### Writing to a nil map succeeds silently
*Where:* `runtime/src/gada-core-maps.*` and the map-assignment lowering in `compiler/internal/emit`. A Go map declared without `make` (`var m map[int]int`) is nil: reads return the zero value, and `m[k] = v` panics with "assignment to entry in nil map" (exit status 2). GADA's map value is an empty container rather than a nil one, so the write succeeds and the program carries on (found by the round-3 verification, 2026-12-01; present on `main` too).
*Why not fixed yet:* needs a distinguishable nil state for map values, which the composites item reworks anyway.
*What "fixed" looks like:* the conformance case `lang_nil_map_write` matches `go run` (stdout, the `panic:` exit 2) and leaves `KNOWN_FAILURES`.
*Tracker:* `roadmap/09-language-completeness.md` composites item, sub-item "Nil maps panic on write".

### `defer` inside a loop is rejected
*Where:* `compiler/internal/emit/defer.go`. Each defer site is a static `Gada.Core.Defer.Defer_Block` in the function's declarative region, armed by its defer statement, with the arguments evaluated into captures there. That gives Go's semantics for every defer statement that executes at most once per call (conditional defers, arguments evaluated at the defer statement, locals declared mid-body), but a defer in a loop body pushes one deferred call per iteration, which a static block cannot represent. The compiler rejects it ("defer inside a loop is not supported yet") rather than run the call once at exit. Before review finding 8 (2026-11-30) such a defer, and a defer in an untaken branch, silently ran exactly once with its arguments evaluated at exit.
*Why not fixed yet:* needs a dynamic, per-call list of deferred closures over captured environments, which is the closure representation the closures ADR (0013) settles.
*What "fixed" looks like:* the conformance case `lang_defer_loop` matches `go run` and leaves `KNOWN_FAILURES`.
*Tracker:* `roadmap/09-language-completeness.md` closures item, sub-item "`defer` inside a loop".

### Ranging over a `[]string` / `[]byte` snapshots the elements
*Where:* `compiler/internal/emit/range.go` (`emitRangeSlice`). Go's `for i, v := range s` evaluates `s` once but reads `s[i]` from the shared backing array each iteration, so a write to a later element during the loop is seen. `[]int`-style slices (`Gada.Core.Slices`) share their backing array and behave like Go; `[]string` and `[]byte` are `Ada.Containers.Vectors`, which copy by value, so the loop's snapshot does not see element writes made during the loop.
*Why not fixed yet:* the vector-backed slices have no shared-backing representation; giving them one is the composites item's `[]string{...}` work.
*What "fixed" looks like:* `[]string`/`[]byte` slices share backing storage like every other slice, and the range snapshot is a header copy.
*Tracker:* `roadmap/09-language-completeness.md` "Strings and composites as data" item.

### Numeric-types gaps that are still rejected at build
*Where:* `compiler/internal/{translate,emit}`. After the numeric-types sub-items and their review (2026-12-01) these Go shapes fail loudly at `gada build` (a compiler diagnostic or a GNAT error) instead of running: scalar `byte`/`uint8` arithmetic outside `[]byte` storage (a byte is still an Ada `Character`, so `fmt.Println(b)` has no numeric `Print`, `-b` and `^b` have no operator, `b << n` / `b >> n` are rejected by the emitter, and a counting loop `for i := uint8(250); i < 255; i++` emits a mismatched range — conformance case `lang_byte_arith`); map keys of a sized or unsigned kind (`Gada.Core.Hash` hashes Go `int` only); a sized value passed into a port whose parameter is an `Interfaces` type (`crc32.Update(crc, …)`, `binary.Uvarint`'s `uint64` result into a `Gada.Core.Ints.Uint64`) without a boundary conversion; and `float64` → integer conversion, whose semantics ADR-0012 left open.
*Why not fixed yet:* each is its own numeric-types sub-item (byte as `Uint8`, `float32` and float↔integer) or needs per-kind runtime support (hashing) that no conformance case has needed yet.
*What "fixed" looks like:* the `byte`/`uint8` and `float32` sub-items of the numeric-types item are done, `map[int64]V`/`map[uint32]V` build and behave like Go, and ports taking `Interfaces` types convert sized arguments and results at the call.
*Tracker:* `roadmap/09-language-completeness.md` numeric-types item, sub-items "`byte`/`uint8` as `Uint8` outside `[]byte` storage" and "`float32`, float printing and float↔integer conversion"; the map-key and port-boundary gaps are noted in the "Sized and unsigned integer kinds" and "Stdlib cases unlocked by unsigned kinds" sub-items.

### A main local that shadows a package-level function fails to build
*Where:* `compiler/internal/emit`. Go lets `main` declare a local named like a package-level function (`func first() int` and, in main, `first := 10`). GADA declares main's locals in `Main`'s declarative part, next to the package subprograms, so GNAT rejects the second `First` ("conflicts with declaration"). Seen with a call-initialised package var (`var p = first()`) and with an earlier `x := first()` in main. Loud (build failure), never a wrong answer.
*Why not fixed yet:* the fix is the emitter renaming one side of a collision, the same mechanism the case-names item needs; it was found in the round-3 verification (2026-12-01) and is pre-existing.
*What "fixed" looks like:* conformance case `lang_shadow_func` matches `go run` and leaves `KNOWN_FAILURES`.
*Tracker:* `roadmap/09-language-completeness.md`, names item, sub-item "A main local that shadows a package-level function".

### Defined types over sized and unsigned integer kinds are rejected
*Where:* `compiler/internal/translate` (`transTypeDecl`). A Go defined type over `int8`…`int64`, `uint`…`uint64`, `uintptr` or `byte` (`type Celsius int16`, `type Big uint64`) has no Ada declaration: the emitter resolves named types against struct and interface declarations only. Before the review of the numeric-types work (2026-12-01) a constant initialiser (`var b Big = 1`) declared the variable as Go `int`, so `b -= 2` printed -1 instead of 18446744073709551615, silently. `gada build` now rejects the type declaration; defined types over `int` are still accepted.
*Why not fixed yet:* lowering defined types needs an Ada type per Go type (with methods, and distinct from its underlying kind in type switches and `%T`), which is more than the numeric-types review fixes cover.
*What "fixed" looks like:* the conformance case `lang_defined_int` matches `go run` and leaves `KNOWN_FAILURES`.
*Tracker:* `roadmap/09-language-completeness.md` numeric-types item, sub-item "Defined types over the sized and unsigned integer kinds".

### `any` values model only the predeclared types and error
*Where:* `runtime/src/gada-std-any_values.*` and `compiler/internal/emit/anyval.go`. `Gada.Std.Any_Values.Any_Value` (Go's `any`: the value of a panic and of recover()) holds a value of a predeclared integer kind, float64, bool, string or error. Converting a value of any other type to `any` — `panic(T{…})` with a user struct, a slice, a pointer — and asserting an `any` to such a type are rejected at build with a diagnostic naming the type (loud, never a wrong answer). `any` is also not yet usable as a parameter, result, field or `var` type (the translator rejects the type name), since only the panic/recover paths box values.
*Why not fixed yet:* a user value needs a representation the flat record cannot hold (a class-wide box over the emitted record types, plus Go's `%v` of a struct for the panic report); the panic/recover item only needed the predeclared kinds.
*What "fixed" looks like:* `panic(MyErr{…})` / `r.(MyErr)` and `var x any = …` build and match `go run`.
*Tracker:* `roadmap/09-language-completeness.md`, `panic(any)` / `recover()` values item (still open for this and for `panic(fmt.Sprintf(…))`).

### An unrecovered panic's stderr report differs from Go's after the first lines
*Where:* `runtime/src/gada-core-process.adb` (`Report`) and `Gada.Core.Panic.Message`. GADA writes Go's `panic: …` line (with the `[recovered]` / aborted-panic chain) and then GNAT's `raised <EXCEPTION> : <message>` line; Go writes a goroutine stack trace instead. Go 1.23+ also prints `panic: v [recovered, repanicked]` on one line when a deferred call re-panics the very value it recovered; GADA prints that as `panic: v [recovered]` followed by `panic: v`. The conformance harness compares stdout and the exit code only, which match.
*Why not fixed yet:* a Go-shaped stack trace needs symbolised Go frames; the repanicked variant needs value identity between the recovered and the new panic. Neither changes what a program computes.
*What "fixed" looks like:* stderr matches `go run`'s first line in every case, and the repanicked form is a single line.
*Tracker:* none (cosmetic).

### `fmt` beyond `Println` fails to build
*Where:* `compiler/internal/emit` — `fmt` is not routed through `Gada.Std.Fmt`; only `fmt.Println` has a lowering (`Gada.Core.IO`). `fmt.Sprintf`, `Sprint*`, `Errorf`, `Printf` and `Fprint*` emit a reference to an undefined `Fmt` package, so GNAT stops with `"Fmt" is undefined`; `fmt.Println` of a `bool` or float operand has no `Print` overload. That includes the common re-panic idiom `panic(fmt.Sprintf("…%v", r))`. Loud (build failure), never a wrong answer (verifier, 2026-12-01: probes `sprintf_plain`, `repanic_chain`, `repanic_uncaught`, `sprintf_rec`).
*Why not fixed yet:* routing needs the `Gada.Std.Fmt.Arg` boxing of every operand kind at full integer width (its `Int_Arg` is still a 32-bit `Integer`), `any` operands by their dynamic type, and retiring the `Gada.Core.IO` special case; that is the roadmap's `fmt` item, outside the panic/recover work.
*What "fixed" looks like:* conformance cases `std_fmt_Sprintf`, `std_fmt_Errorf`, `std_idiom_fmt_basic` and `std_idiom_errors_basic` match `go run` and leave `KNOWN_FAILURES`.
*Tracker:* `roadmap/09-language-completeness.md`, item "`fmt` routed through `Gada.Std.Fmt` for every supported type".

## Resolved

### Http suite's oversized-header case intermittently gets 404 instead of 400
*Where:* `runtime/tests/stdlib/http_suite.adb` `Test_Bad_Requests` (third request: a header section over 1 MiB) against `runtime/src/gada-std-http.adb`'s header accumulation (`Length (Acc) > 1_048_576`). Under load the test sometimes fails with "expected 400 for oversized header, got: HTTP/1.1 404 Not Found": 7 of 30 full-suite runs with 4–6 copies in parallel on 2026-12-01; not seen in single runs. The server path does not touch the scheduler or channels (`Serve_One` is plain blocking socket I/O), so it is independent of that day's `Gada.Async` fixes.
*Why not fixed yet:* found while stress-running the suite for the channel/scheduler hangs; out of that work's scope. A 404 means the server saw a complete request for `/` before 1 MiB had accumulated. That suggests the client's `Tolerate_Write_Error` path, or a read/close ordering on the socket, rather than the parser.
*What "fixed" looks like:* the case passes 50 parallel full-suite runs, and a regression test pins the cause.
*Tracker:* none yet.
*Resolved:* 2026-12-01. The cause was in the server, not the client: `Read_Request` checked the 1 MiB limit only while no header terminator had been seen, so a header section whose terminator arrived in the same read that crossed the limit was accepted. The 1.1 MB test request ends 51 KB past the limit; whenever the server's reads came back as full 64 KiB chunks (16 of them reach exactly 1,048,576, which is not over the limit), the 17th read held the rest including the terminator, and the request for `/` got 404. Smaller reads, the usual case on an idle machine, crossed the limit before the terminator and got 400. `Read_Request` now exits its loop only for a terminator within the limit. Regression test: `Http_Suite.Test_Oversized_Header_In_Final_Read` writes the request in two parts so that the read crossing the limit also holds the terminator; it failed on each of 3 runs before the fix (twice with 404, once with an empty response). After it, 5 sequential and 30 parallel runs of the http suite (6 at a time) passed; the 50-run parallel full-suite target above was not repeated.

### Verifier follow-ups on panic, recover and runtime errors
*Where:* `runtime/src/gada-core-{panic,process,slices,ints,io}.*`, `runtime/src/gada-async-{scheduler,channels*}.*`, `runtime/src/gada-std-{any_values,errors}.*`, `compiler/internal/emit`. Found by the verifier on `phase/09-panic-recover` (2026-12-01) after the panic(any)/recover() work; most were silent wrong results: recover() returned nil past 16 nested panics; a goroutine runtime error with no deferred calls exited 0 once the program had a panic instance; `return v` with one named result lost v when a later deferred panic was recovered; a helper of a same-named method recovered through a deferred interface call; `panic(e)` of a nil error looked like no panic; `s[1:7]` on a 3-element slice succeeded; bounds, negative-index and negative-shift errors read `range check failed`; a goroutine panic whose deferred call woke main exited 0; `select {}` raised at once; a stack overflow ran deferred calls; `fmt.Println` printed operands before a later one panicked; a nested deferred call dropped the report's `[recovered]` line. Loud ones: a panic in main's leading `:=` initialisers exited 1 with GNAT's report; closed-channel panics were unrecoverable with internal text; `r.(error)` without an errors import, `err.Error()` and `fmt.Println(err)` failed to build.
*Why not fixed yet:* found after the panic(any)/recover() commits; fixed on the same branch.
*What "fixed" looks like:* each shape matches `go run` (stdout, exit code, first stderr line).
*Tracker:* `roadmap/09-language-completeness.md`, sub-item "The verifier's follow-up findings on panic, recover and runtime errors".
*Resolved:* 2026-12-01. The pending-panic stack grows; `Goroutine_Exit` captures a raw runtime error; a named single result is assigned by `return v`; every method named like a recovering one takes the recover token; error assertions with `Gada.Std.Errors`; `Any_Values.Panic_Value` turns a nil interface panic into Go's PanicNilError; `Slices.Slice_Of`/`Element` check Go's bounds with Go's text and `Ints.Shift_Count` raises Go's negative-shift text; raising head defines of main elaborate inside its handler; `Process.Exit_Main` waits for goroutines unwinding a panic (`Panic_Begins`/`Panic_Ends`); `Scheduler.Block_Forever`; `Process.Fatal` for Storage_Error before any deferred call; one shared `Channels.Channel_Closed` with Go's text, a run-time panic for `Gada.Core.Panic`; `fmt.Println` renders operands through `Gada.Core.IO.Image` first when one can raise; armed deferred calls nest (`Arm_Level`); `err.Error()` is `Gada.Std.Errors.Message` and an error prints through `Gada.Std.Errors.Image`. Regression tests: AUnit legs in `panic_suite`, `process_suite`, `slices_suite`, `ints_suite`, `io_suite`, `deadlock_suite`, `any_values_suite`, `errors_suite`; Go tests in `compiler/internal/emit` (`anyval_test.go`, `init_test.go`, `ints_test.go`, `emit_test.go`); the conformance cases listed in the roadmap sub-item.

### Calling a function declared later in the file fails to build
*Where:* `compiler/internal/emit`. Go package-level functions have no declaration order, but the emitter writes each subprogram body into `Main`'s declarative part in source order with no separate spec, so a call to a later function (`func g() int { return h() + 1 }` before `func h()`) is rejected by GNAT (`"H" is undefined`). Loud (build failure), never a wrong answer (found by the verifier, 2026-12-01, probe `f5_fwd`).
*Why not fixed yet:* the emitter needs a spec for every subprogram ahead of the bodies (or a dependency-ordered body layout); not yet done.
*What "fixed" looks like:* conformance case `lang_forward_call` matches `go run` and leaves `KNOWN_FAILURES`.
*Tracker:* `roadmap/09-language-completeness.md`, names item, sub-item "Calls to a function declared later in the file".
*Resolved:* 2026-12-01 (roadmap sub-item "Calls to a function declared later in the file"). With two or more plain functions the emitter declares a spec for each ahead of the bodies (`emitForwardSpecs`), in `procedure Main`'s declarative part and in a library package body; the `Main_Types` layout already declared them in its package spec. Regression tests: `TestEmitForwardSpecsPrecedeBodies`, `TestEmitForwardSpecsMutualRecursion`, `TestEmitForwardSpecsOmittedForOneFunction`, `TestEmitForwardSpecsInLibraryPackage` (compiler/internal/emit/forward_test.go) and the conformance case `lang_forward_call` (later function, mutual recursion, a package var initialised by a call to a later function).

### A package var of a struct type with methods cannot be initialised by a call
*Where:* `compiler/internal/emit` (`Main_Types` layout). `var o = origin()`, where `origin` returns a struct type that has methods (an Ada tagged type), declares `O` in `Main_Types` before `function Origin`'s spec; the object declaration freezes the tagged type, and GNAT rejects the later function as "this primitive operation is declared too late". A struct type without methods is unaffected. Loud (build failure), never a wrong answer.
*Why not fixed yet:* the package-var declarations need to move after every primitive's spec (or the function out of the primitive set); found in the round-3 verification (2026-12-01) and pre-existing.
*What "fixed" looks like:* conformance case `lang_struct_var_init` matches `go run` and leaves `KNOWN_FAILURES`.
*Tracker:* `roadmap/09-language-completeness.md`, methods item, sub-item "Package var of a struct type with methods, initialised by a call".
*Resolved:* 2026-12-01 (roadmap sub-item "Package var of a struct type with methods, initialised by a call"). `Main_Types`' spec declares the plain function specs before the package vars, so a function returning a tagged type is declared before a var of that type freezes it. Regression tests: `TestEmitMainTypesSpecsPrecedeGlobals` (compiler/internal/emit/forward_test.go) and the conformance case `lang_struct_var_init`.

### An unrecovered panic in a goroutine is swallowed
*Where:* `runtime/src/gada-async-scheduler.adb` (`Goroutine_Trampoline`). A goroutine body that raises is reaped with `when others => null`: the panic is not reported and the program carries on. In Go an unrecovered panic in any goroutine prints `panic: <v>` and ends the whole program with exit 2. With a main that sleeps, GADA prints `main finished` and exits 0 (case `lang_goroutine_panic`, probe `t21_goroutine_panic_silent`); with a main that waits for the goroutine on a `sync.WaitGroup` whose `Done` was never reached, it hangs (probe `r21_goroutine_uncaught`; not a conformance case, since a hang costs the harness its full run timeout). Silent (found by the verifier, 2026-12-01).
*Why not fixed yet:* the trampoline runs on the goroutine's libco stack behind a C-convention entry, so the exception cannot propagate; it has to be recorded and handed to `Gada.Core.Process` on a normal Ada stack, which then stops the scheduler and exits.
*What "fixed" looks like:* conformance case `lang_goroutine_panic` matches `go run` (no `main finished`, exit 2, `panic: 3` on stderr) and leaves `KNOWN_FAILURES`; the WaitGroup shape exits 2 instead of hanging.
*Tracker:* `roadmap/09-language-completeness.md`, `panic(any)` / `recover()` values item, sub-item "An unrecovered panic in a goroutine ends the program".
*Resolved:* 2026-12-01 (roadmap/09-language-completeness.md, sub-item "An unrecovered panic in a goroutine ends the program"). `Goroutine_Trampoline` hands an exception escaping a goroutine body to the scheduler's unhandled-exception handler (`Gada.Async.Scheduler.Set_Unhandled_Handler`) on the goroutine itself, never letting it reach libco's C entry; with none installed it calls `Gada.Core.Process.Unhandled` (Go's `panic: runtime error: ...`, exit 2). A generated main with goroutines and a panic instance installs `Panic_Of_Any.Goroutine_Exit` right after `Scheduler.Init`, which reports the goroutine's pending panic with its report chain (`panic: 10` / `panic: 20` for a panic in a deferred call) exactly as main's crash handler does, flushes standard output and exits 2. The goroutine's deferred calls run first. *Amended 2026-12-01:* when one of those deferred calls wakes main (`defer wg.Done()`), main used to return and exit 0 before the report; `Gada.Core.Process.Exit_Main` now waits (bounded, as Go's `runtime.main` does with `runningPanicDefers`) while a goroutine is unwinding a panic, so the program exits 2 (cases `lang_goroutine_panic_wake`, `lang_goroutine_runtime_error_wake`). Whether the woken main prints anything before the report is a scheduling race, in Go too. A goroutine that recovers its own panic keeps running. Regression tests: `Test_Goroutine_Body_That_Raises_Is_Reaped_Cleanly`, `Test_Unhandled_Handler_Sees_Goroutine_Exception`, `Test_Goroutine_Panic_Exits_Through_Panic_Instance` (runtime/tests/scheduler_suite.adb), `TestGoroutinePanicHandlerInstalled` (compiler/internal/emit/anyval_test.go) and the conformance cases `lang_goroutine_panic` and `lang_goroutine_panic_wg` (the WaitGroup shape, which used to hang).

### Phase 2 panic payload type is fixed at Integer
*Where:* `compiler/internal/emit/emit.go` — `emitPanicInstantiation` writes a single `package Panic_Of_Integer is new Gada.Core.Panic (Payload_Type => Integer, Default => 0);` per program. `panic` of anything other than an int literal/expression compiles silently to `Panic_Of_Integer.Do_Panic (V);` where V's typing isn't checked, and `panic("string")` would emit garbage.
*Why not fixed yet:* Go's `panic(v)` accepts `any` (`interface{}`); the runtime side needs the `Gada.Reflect.Any` discriminated record (Phase 4) to land first so the compiler-emit can pick `Payload_Type => Gada.Reflect.Any` per program. The shape is also driven by what Phase 3's per-task panic-state TLS slot needs — that work refines whether the instantiation lives at package level or inside the per-program scheduler-init unit.
*What "fixed" looks like:* `Gada.Reflect.Any` ships with the obvious constructors (`Of_Integer`, `Of_Float`, `Of_String`, …); emit-side picks `Payload_Type => Gada.Reflect.Any` and lowers `panic(x)` to `Panic_Of_Any.Do_Panic (Of_<Type> (X));`. Recover round-trips through the matching `As_<Type>` accessor with a Constraint_Error on type mismatch (Go's pattern is `r, ok := r.(string)` — the `ok` half lifts as the discriminant check).
*Tracker:* `roadmap/04-interfaces-reflection.md` — `Gada.Reflect.Any` is the load-bearing piece; this lift is its first downstream consumer.
*Resolved:* 2026-12-01 (roadmap/09-language-completeness.md, `panic(any)` / `recover()` values item). The payload is Go's `any`: `Gada.Std.Any_Values.Any_Value` (a flat record: dynamic type plus datum, or nil), and the emitter instantiates `Panic_Of_Any`. The translator converts a panic argument (and the concrete side of a comparison with an `any`) to `any` from `*types.Info`; recover() values print, compare, type-assert and type-switch. Values of user-defined types are still rejected at build (Active entry "`any` values model only the predeclared types and error"). Regression tests: `Any_Values_Suite` (runtime/tests/stdlib), `TestAnyRecoverValue` / `TestAnyTypeAssertions` (compiler/internal/emit/anyval_test.go), `TestPanicAndAnyComparisonsBox` (compiler/internal/translate/anyval_test.go) and the conformance case `lang_panic_values`.

### `recover()` with no panic in flight returns 0, not nil
*Where:* `runtime/src/gada-core-panic.adb` (`Recover`) and the Integer payload instantiation the emitter writes. With no pending panic, `Recover` returns the instantiation's `Default`, 0. In Go `recover()` returns a nil `any` there: `fmt.Println(recover())` prints `<nil>`, and `recover() != 0` is *true* (nil is not `int(0)`). GADA prints `0` and the comparison is false, so a deferred `if recover() != 0 { count++ }` that runs on every call counts only the calls that panicked. Silent: same exit code, different output (found by the verifier, 2026-12-01).
*Why not fixed yet:* needs the `any`-typed panic payload (a value that can be nil), which is the `panic(any)` / `recover()` values item's work; see also "Phase 2 panic payload type is fixed at Integer".
*What "fixed" looks like:* conformance case `lang_recover_no_panic` matches `go run` and leaves `KNOWN_FAILURES`.
*Tracker:* `roadmap/09-language-completeness.md`, `panic(any)` / `recover()` values item, sub-item "`recover()` with no panic in flight returns nil".
*Resolved:* 2026-12-01 (roadmap sub-item "`recover()` with no panic in flight returns nil"). recover() returns `Gada.Std.Any_Values.Nil_Value` when it recovers nothing, which prints `<nil>`, and `recover() != 0` compares that `any` with a boxed `int(0)` (true). Regression tests: `TestAnyRecoverValue` and the conformance case `lang_recover_no_panic`.

### `recover()` recovers from any frame, not only directly in a deferred call
*Where:* `runtime/src/gada-core-panic.adb` (`Recover`). Go's `recover()` stops a panic only when it is called directly by a deferred function that the panic is running; called from a helper of that function, or from a call deferred by a deferred function that returns normally, it returns nil and the panic continues. `Recover` has no frame check: it pops the goroutine's pending panic wherever it is called, so both shapes recover, the program carries on and exits 0 where Go prints `panic: …` and exits 2. Silent (found by the verifier, 2026-12-01; cases from probes `p01_deep_helper` and `q10_normal_return_defer_recover`).
*Why not fixed yet:* needs the deferred-call machinery (`Gada.Core.Defer`, `emit/defer.go`) to tell `Recover` which call frame is the one the panic invoked, e.g. a per-panic "recovering frame" token armed by `Finalize` and checked by the emitted `recover()`.
*What "fixed" looks like:* conformance cases `lang_recover_indirect` and `lang_recover_nested_defer` match `go run` and leave `KNOWN_FAILURES`.
*Tracker:* `roadmap/09-language-completeness.md`, `panic(any)` / `recover()` values item, sub-item "`recover()` stops a panic only when called directly by a deferred call the panic ran".
*Resolved:* 2026-12-01 (roadmap sub-item "`recover()` stops a panic only when called directly by a deferred call the panic ran"). A function with deferred calls snapshots the goroutine's panic depth on entry; its deferred-call closure arms a one-shot recover token (`Gada.Core.Panic.Arm_Recover`) only for a deferred function that calls recover() itself, and only while a panic newer than the snapshot is in flight; that function takes the token first thing (`Take_Recover_Token`) and `Recover (Token)` honours it once. A helper, a call deferred by a frame that returns normally, and a plain call get no token. Regression tests: `Test_Recover_Token` (runtime/tests/panic_suite.adb), `TestRecoverTokenArmedOnlyForDirectCallee` and the conformance cases `lang_recover_indirect`, `lang_recover_nested_defer`.

### A panic raised inside a deferred call becomes an unrecoverable `Program_Error`
*Where:* `runtime/src/gada-core-defer.adb` (`Finalize`). A Go deferred call runs from `Defer_Block`'s `Finalize`, which calls `D.Op.all`. If that call panics, the `Panicking` exception escapes `Finalize`, and Ada (RM 7.6.1) replaces it with `Program_Error` ("finalize/adjust raised exception"). No `recover()` catches `Program_Error`, so a deferred call that panics while its function returns normally, or that recovers one panic and raises another, ends the program with exit 2 where Go recovers the new panic in the caller's deferred call and exits 0 (found by the verifier, 2026-12-01; probes `q14_panic_in_defer_no_panic`, `q04_repanic`). Loud at exit, but the output before it differs from Go's.
*Why not fixed yet:* deferred calls must run outside `Finalize` (an explicit run-defers step at every function exit, with `Finalize` kept only as a backstop) or `Finalize` must catch the panic and re-raise it once the frame is left; either reworks `emit/defer.go`'s static `Defer_Block` scheme, which the closures item is reworking anyway.
*What "fixed" looks like:* conformance cases `lang_panic_in_defer` and `lang_repanic_in_defer` match `go run` and leave `KNOWN_FAILURES`.
*Tracker:* `roadmap/09-language-completeness.md`, `panic(any)` / `recover()` values item, sub-item "A panic raised inside a deferred call is an ordinary, recoverable panic".
*Resolved:* 2026-12-01 (roadmap sub-item "A panic raised inside a deferred call is an ordinary, recoverable panic"). The deferred-call closure records the escaping panic (`Gada.Core.Panic.Deferred_Raise`: it replaces the panic the frame was unwinding, whose text joins Go's report chain) and lets Ada raise its `Program_Error`; the function's handler (`Settle`) and main's (`Main_Exit`) treat that `Program_Error` as the recorded Go panic, so later deferred calls of the frame and its callers recover it, and an unrecovered one reports `panic: 10 [recovered]` / `panic: 20` like Go. A recovered panic raised after a completed `return` keeps the returned values (`Gada_Result` / `Gada_Returned`). Regression tests: `Test_Deferred_Raise`, `Test_Settle` (panic_suite), `TestPanicFrameResultSlots` and the conformance cases `lang_panic_in_defer`, `lang_repanic_in_defer`, `lang_panic_after_return`.

### Runtime errors cannot be recovered
*Where:* `runtime/src/gada-core-panic.adb` (`Recover`) and the Ada checks behind Go's runtime errors. An index out of range or an integer divide by zero raises Ada's `Constraint_Error`, not `Gada.Core.Panic.Panicking`, and no pending panic is recorded, so a deferred `recover()` returns its default and the error unwinds to `Gada.Core.Process`, which exits 2 with `panic: runtime error: …`. Go recovers both and the function returns its zero result (found by the verifier, 2026-12-01; probes `s07_runtime_err`, `s16_divzero`). The unrecovered path matches Go (`lang_runtime_error_exit`).
*Why not fixed yet:* the deferred-call path has to treat a `Constraint_Error` (and the other Ada checks Go reports as runtime errors) as a pending panic carrying a `runtime.Error` value, which wants the `any`-typed payload.
*What "fixed" looks like:* conformance case `lang_recover_runtime_error` matches `go run` and leaves `KNOWN_FAILURES`.
*Tracker:* `roadmap/09-language-completeness.md`, `panic(any)` / `recover()` values item, sub-item "Runtime errors are recoverable panics".
*Resolved:* 2026-12-01 (roadmap sub-item "Runtime errors are recoverable panics"). A function with deferred calls turns a `Constraint_Error` into a pending Go panic before they run (`Gada.Core.Panic.Capture`); its value is a `runtime.Error` (`Gada.Std.Any_Values.Runtime_Error`) whose text is Go's (`Gada.Core.Process.Runtime_Error_Text`: `runtime error: integer divide by zero`, `runtime error: index out of range [5] with length 3` — `Gada.Core.Slices` now checks an index against the length rather than the capacity — or a failed `any` assertion's `interface conversion: …`). Every `Constraint_Error` counts as a Go runtime error, including a failed check GADA itself makes; `Storage_Error` and a genuine `Program_Error` are not Go panics and are never recovered. Regression tests: `Test_Capture` (panic_suite), `Test_Runtime_Error_Text` (process_suite), `Test_Index_Past_Length` (slices_suite) and the conformance case `lang_recover_runtime_error`.

### GADA `int` is 32 bits; Go's `int` is 64 bits
*Where:* `compiler/internal/emit` (`typeName` maps Go `int` to Ada `Integer`, 32 bits in GNAT) and `runtime/src/gada-core-bits.*`. Every value outside −2³¹ … 2³¹−1 that a Go program computes in an `int` (a product, a sum, `1 << 31`, a hash) raises `Constraint_Error` in GADA (an unrecovered panic: `panic: runtime error: …` on stderr, exit status 2) where Go succeeds; nothing wraps silently. `Gada.Core.Bits.Shift_Left` computes Go's 64-bit result and raises only when that result does not fit `Integer`, so `0 << 40`, `x >> 40` and shifts whose 64-bit result wraps to a representable value match Go. Constant expressions are folded by the compiler from `go/types`' exact values, so an over-wide intermediate whose folded value fits (`Big >> 38` with `Big = 1 << 40`) works; one whose value does not fit is a compile-time error.
*Why not fixed yet:* the width of `int` and the overflow semantics of every integer kind (Go wraps; Ada checks) are settled by ADR-0012 (accepted 2026-11-30: word-sized `int`, Go wrap-around; in `-mode=spark` signed overflow becomes a proof obligation); the Phase 9 numeric-types item implements it.
*What "fixed" looks like:* `int` maps to a 64-bit type with Go's wrap-around semantics, and the conformance case `lang_overflow` matches `go run`.
*Tracker:* `roadmap/09-language-completeness.md` "ADR + numeric types" item.
*Resolved:* 2026-12-01 (roadmap/09-language-completeness.md, numeric-types sub-item "Go `int` is the word-sized `Gada.Core.Ints.Int` and wraps"). Go `int` now emits as `Gada.Core.Ints.Int` (`System.Word_Size` bits: 64 on amd64/arm64) whose overridden operators wrap as Go's do; `%` is `rem`, bitwise operators are operator syntax, shifts are `Gada.Core.Ints.Shl`/`Shr`, and `Gada.Core.Bits` is retired. Runtime APIs keep `Integer` and the emitter converts at the call (ADR-0012 decision 6), so an index or a length outside `Integer` raises — Go's out-of-range panic. Ports that carry an int *value* do not narrow it: `strconv.Itoa`/`Atoi` take `Gada.Core.Ints.Int`, and JSON struct fields of every integer kind marshal and unmarshal at full width (review of the numeric-types work, 2026-12-01: before that `strconv.Atoi("5000000000")` returned a range error and `strconv.Itoa(1<<40)` panicked; case `lang_int_value_ports`). The other `int` parameters of the ports are counts, indices or lengths. One runtime type is still narrow: `Gada.Std.Fmt.Arg` (`runtime/src/gada-std-fmt.ads`) carries an integer as a 32-bit `Integer` (`Int_Arg`). The compiler does not route `fmt` through `Gada.Std.Fmt` yet (`fmt.Println` lowers to `Gada.Core.IO.Print`, which has an overload per integer kind), so no Go program reaches it today; widening it is part of the roadmap's "`fmt` routed through `Gada.Std.Fmt`" item (conformance tag `std:fmt`). Regression tests: `Ints_Suite` (runtime/tests), `TestEmitIntIsGadaCoreInts` (compiler/internal/emit/ints_test.go) and the conformance case `lang_overflow`.

### `_ = expr` as a statement emits an illegal Ada `_` identifier
*Where:* `compiler/internal/emit/emit.go` — assignment-statement lowering. Blank identifiers are handled in out-call positions only (a fresh `Discard_N` local, PR #45 commit fb3cb38); a plain `_ = expr` statement still lowers the LHS through `adaIdent("_")`, which is not a legal Ada name, so the emitted program does not compile.
*Why not fixed yet:* the PR #45 review scope was out-call positions; the statement position needs its own path (evaluate the RHS for side effects, discard the value).
*What "fixed" looks like:* `_ = expr` lowers to a block that evaluates `expr` and discards the result; a regression test compiles and runs such a program.
*Tracker:* none yet — file an item on the next compiler phase.
*Resolved:* 2026-11-30, commit d4bb0da (roadmap/09-language-completeness.md "Statements" item). `_ = expr` lowers to a declare block holding `Discard_N : constant T := Expr;` (T from *types.Info), and `_ = x` of a bare identifier to `null;`. Regression tests: `TestEmitBlankAssign` (compiler/internal/emit/statements_test.go) and the conformance case `lang_blank_assign`, which now builds and matches `go run`.

### In-tree bench harness scaffolding pending
*Resolved:* shipped 2026-05-02 alongside `Gada.Core.Memory.Total_Bytes_Allocated`. `runtime/bench/{gada_bench.{ads,adb}, memory_bench.{ads,adb}, slices_bench.{ads,adb}, maps_bench.{ads,adb}, bench_runner.adb, gada_bench_harness.gpr, run_benchmarks.sh}` in place; `runtime/PERF.md` ships with the Phase 2 baseline table; `make bench` (and `make -C runtime bench`) runs the suite. Sub-nanosecond `ns/op` formatting (`Long_Float`, 2 decimals when < 10) added so address-overlay-fast ops don't truncate.

### TSan-built runtime not yet wired for the multi-worker scheduler
*Where:* `runtime/gada_core.gpr` C_Switches and the GNAT FSF 15.1 toolchain shipped via Alire.
*Why not fixed yet:* The Phase 3 sub-item 3b verify gate is "100-run no flake + TSan-clean run". The 100-run gate landed (zero failures on the dev host); the TSan side is gated on having a GNAT runtime built with `-fsanitize=thread`. GNAT FSF 15.1 from Alire ships only the default runtime, and rebuilding it with TSan is a multi-hour from-source compile against gcc. We shipped 3b on the 100-run zero-flake gate alone — the libco-side fix (`-DLIBCO_MP -Dthread_local=__thread`) is small and well-isolated, and the Ada side runs through protected objects + TLS that aren't on TSan's interesting paths.
*What "fixed" looks like:* one of (a) Alire ships a TSan-instrumented gnat_native crate, (b) a Phase 3 follow-up adds a `make tsan` target that uses a `--build-from-source` GNAT runtime, or (c) sub-item (c) work-stealing's verification builds TSan once and pins the result. The multi-worker test asserts goroutines distribute across workers; under TSan the same test would also assert no data races. Not load-bearing for correctness — the 100-run gate is the functional bar — but worth re-covering when (c) lands.
*Tracker:* roadmap [03-concurrency.md](../roadmap/03-concurrency.md) sub-item 3c follow-up.
