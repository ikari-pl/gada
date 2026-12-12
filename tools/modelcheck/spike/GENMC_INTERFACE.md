# How GenMC is driven (GenMC 0.20.0, commit fab5bba, verified on LLVM 21.1.8 and 22.1.8, linux/arm64 container)

Everything marked [tested] was run in the `genmc-spike:llvm21` image; [source] was read in GenMC's source/manual only.

## Running it

    docker build --build-arg LLVM_VER=21 -t genmc-spike:llvm21 -f Dockerfile.genmc .   # ~2 min
    ./genmc-run.sh genmc -rc11 --disable-estimation path/under/shared/file.ll            # mounts this folder at /shared (cwd)
    # equivalent: docker run --rm -v "$PWD":/shared -w /shared genmc-spike:llvm21 genmc -rc11 file.ll

General form: `genmc [OPTIONS] -- [CLANG FLAGS] <input file>`.
Exit code: 0 = verified, 42 = error found (assertion, race, unordered writes, mixed-size, unknown external...). [tested]
Output lines to parse: `No errors were detected.` / `Error: <kind>!` + `Assertion violation: <expr>`,
`Number of complete executions explored: N`, `Number of blocked executions seen: N`, `Total wall-clock time: Xs`.

## Input formats [tested]

Dispatch is by file extension only (lli/main.cpp `determineLang`):

| extension | what GenMC does |
|---|---|
| `.ll` | parsed directly with `llvm::parseIRFile` - no clang. **Bitcode content in a file named `.ll` also works** (parseIRFile sniffs the magic). |
| `.bc` (and anything else that is not .ll/.rs/.toml) | handed to `clang -S -emit-llvm -g ... -I<genmc headers>`; clang passes bitcode through, so **`genmc file.bc` works** too. |
| `.c` / `.cpp` | compiled by the image's clang with GenMC's own header directory first on the include path. |
| `.rs`, `Cargo.toml` | Rust route (not built in this image). |

There is no flag to select the input language; name the file `.ll` (text or bitcode) or `.bc`.

Linking several modules: `--extra-input=<file>` builds/parses a second file and links it in.
`genmc --extra-input=ops.bc harness.c` [tested, both .bc and .ll as the extra input] - this is the
recommended Ada route: **C harness (threads + asserts) as the main input, Ada-generated .bc/.ll as --extra-input**.
Pre-linking with `llvm-link a.bc b.ll -o all.bc` and running `genmc all.bc` also works [tested].

LLVM version rule [tested]: textual .ll written by LLVM 22 was REJECTED by the LLVM 21 build
("Could not parse LLVM IR", new `memory(...)` attribute syntax). IR must come from the same or an older LLVM
major than the one GenMC is linked against. Prefer .bc over .ll across versions.

Target triple / datalayout: GenMC interprets the IR, it does not codegen. The C ring .ll with its triple
rewritten to `arm64-apple-macosx` and with triple+datalayout deleted both verified identically [tested, 64-bit little-endian only].

Optimisation level [tested on the C ring]: -O0 and -O1 IR verify. **-O2 IR failed with "Error: Mixed-size accesses!"**
(the optimiser merged/vectorised plain stores, then a 32-bit load read part of them). GenMC does not model
mixed-size accesses to the same memory. Produce the IR at -O0 (or -O1) and avoid aggregates that are
written with one width and read with another (memcpy'd records, packed/bitfield records, block-initialised arrays).
`optnone` on functions is fine (plain `clang -O0 -emit-llvm` output verified without `-Xclang -disable-O0-optnone`).
`-g` debug info is optional; with it the error trace prints file:line and variable names.

## Entry point

`main` by default; `--program-entry-function=<name>` picks another function [tested with an `int f(void)`].
No argc/argv are supplied. Global initialisers in the module are honoured; nothing runs before the entry function
(no C++-style ctors were tested - an Ada `adainit`/elaboration procedure would have to be called explicitly from the harness).

## Threads [tested]

GenMC does NOT model `pthread_create` as a symbol. Its own `pthread.h` (in `/usr/local/include/genmc/runtime`,
put first on the include path when GenMC compiles C itself) defines `pthread_create`/`pthread_join` as
always-inline wrappers over GenMC intrinsics. The interpreter only recognises the intrinsics by name:

    declare i32  @__VERIFIER_thread_create(ptr attr, ptr start_routine, ptr arg)   ; returns the thread id; fn is  ptr (*)(ptr)
    declare ptr  @__VERIFIER_thread_join(i64 tid)
    declare i64  @__VERIFIER_thread_self()
    declare void @__VERIFIER_thread_exit(ptr)
    declare void @__VERIFIER_assert_fail(ptr expr, ptr file, i32 line)             ; "Safety violation" + "Assertion violation: <expr>"
    declare void @__VERIFIER_assume_internal(i1 cond, i8 type)                      ; type 0 = user assume
    __VERIFIER_mutex_{init,lock,unlock,trylock,destroy}, __VERIFIER_malloc/_malloc_aligned/_free, __VERIFIER_atexit,
    __VERIFIER_nondet_int, __VERIFIER_loop_begin, __VERIFIER_spin_start, ... (full list: passes/passes/InternalFunction.def)

IR that was compiled against the *system* pthread.h and calls the real `@pthread_create` fails:
`ERROR: Tried to execute an unknown external function: pthread_create` [tested]. Same for glibc's `__assert_fail`.
So pre-built IR must either call the `__VERIFIER_*` names directly (from Ada: `pragma Import (C, ..., "__VERIFIER_thread_create")`),
or - simpler - leave thread creation and assertions to a C harness that GenMC compiles itself.
Ada tasks / protected objects (GNARL) are not expected to work: they lower to calls into libgnarl, which are unknown externals.

## Atomics [tested]

GenMC models the **LLVM atomic instructions**: `load atomic`, `store atomic`, `cmpxchg` (strong and weak),
`atomicrmw` (add, xchg seen in tests), with their LLVM orderings (monotonic=relaxed, acquire, release, acq_rel, seq_cst).
Plain `load`/`store` are non-atomic accesses and take part in data-race detection.
It does **NOT** model libatomic calls: a call to `@__atomic_load_4` gives
`ERROR: Tried to execute an unknown external function: __atomic_load_4` [tested]. The same is expected for
`__atomic_compare_exchange_N`, `__sync_*` if they appear as calls, and for outline-atomics helper calls
(`__aarch64_cas4_acq` etc. only appear after codegen, not in IR, so they should not be an issue).
=> The Ada side must make GNAT-LLVM emit inline atomic instructions (System.Atomic_Operations / GCC `__atomic_*`
intrinsic imports should lower to them); check the .ll with `grep -E "atomicrmw|cmpxchg|load atomic|store atomic|call.*__atomic"`.

## External functions [tested]

Calls to functions that are declared but not defined in the module:
- recognised by name: the `__VERIFIER_*` intrinsics above, plus a tiny builtin table: `printf`, `sprintf`, `fprintf`, `scanf`, `sscanf`,
  `memset`, `memcpy`, `exit`, `abort`, `atexit`; `fopen/fclose/fflush/fprintf` are stubbed to no-ops; `malloc/free` in C go through GenMC's `stdlib.h` wrappers.
- LLVM intrinsics (`llvm.memcpy`, `llvm.lifetime.*`, ...) are lowered; an unknown intrinsic gives a warning [source].
- **anything else, when executed, is a hard error** (exit 42): `ERROR: Tried to execute an unknown external function: <name>` -
  even plain libc such as `getpid` [tested]. There is no native fallback in practice.
- a declaration that is never *reached* at run time is harmless [tested]. So e.g. `__gnat_rcheck_CE_*` declarations for
  runtime checks are fine as long as no check fails on any explored path; a failing check would surface as this error rather than as an assertion.
  Calls that always execute (secondary stack, elaboration, exception setup, `__gnat_malloc`) must be avoided or
  given bodies in the C harness / an extra input.

## Memory models

| flag | model | note |
|---|---|---|
| `-rc11` | RC11 (default) | language-level (C11-style orderings); reports non-atomic data races |
| `-imm` | IMM | "hardware-level" intermediate model, allows load-buffering; dependency tracking, ~1.5-2x slower here |
| `-arm8` | ARMv8 | new in 0.20.0 |
| `-tso` | x86-TSO | |
| `-ra` | RA+RLX | |
| `-sc` | sequential consistency | plain interleaving check |

Caveat [tested]: if the module contains no weak atomics GenMC silently switches to SC ("Automatically adjusting memory model to SC"; `-disable-mm-detector`).

## Other behaviour worth knowing [tested unless noted]

- Stops at the first error; the trace is an execution graph (per-thread event list with the write each read read from).
  `-print-error-trace`, `-dump-error-graph=f.dot` give more [source].
- **"Unordered writes" is treated as an error** (exit 42, "Warning: Unordered writes!") under the default in-place-revisiting
  optimisation: two plain atomic stores to the same location from different threads with no ordering. Not a bug per se;
  `-disable-ipr` turns it off and lets exploration continue to a real assertion. A correct SPMC ring does not trigger it
  (tail has one writer, head is only written by CAS).
- Loops must terminate. CAS-retry loops without side effects are handled automatically (spin-assume; they show up as
  "blocked executions"). Other unbounded loops need `-unroll=N`.
- `--disable-estimation` skips the state-space estimation pre-pass (cleaner output, slightly faster).
- `-nthreads=N` parallelises exploration [source, not needed at this size].
- Data non-determinism (rand, clock, input) is not allowed.
- Under `-arm8` the PLAIN_SLOTS (racy, non-atomic slot) variant was reported as OK with fewer executions than the atomic-slot
  version; under rc11/imm/tso/sc it is reported as "Non-atomic race". Do not rely on -arm8 alone for code with plain shared accesses.

## Addendum: what the GNAT-LLVM IR needed (tested on `gnatllvm/ir/*.bc` as left in this folder, LLVM 21)

1. **System pthread/assert symbols** - the Ada harness imports `pthread_create`, `pthread_join`, `__assert_fail`.
   Fixed without touching the Ada: `--extra-input=genmc-shim.c` (in this folder) gives them bodies over `__VERIFIER_*`.
2. **Struct constants abort the interpreter** - `LLVM ERROR: ERROR: Constant unimplemented for type: %ring__get_RET = type { i8, i32 }`.
   GNAT-LLVM returns `out` scalars / small records as LLVM struct values built from struct constants
   (`insertvalue %ring__get_RET { i8 0, i32 undef }, i32 %x, 1`). GenMC's interpreter (LLVM ExecutionEngine::getConstantValue)
   has no case for ConstantStruct. Every -O level of every variant failed the same way.
   Fix that worked for the **-O0** modules: `ada-ir-to-genmc.sh in.bc out.bc main,ring_owner,ring_thief`
   (strip noinline/optnone, internalize, inline, instcombine, sroa, globaldce - folds the struct values away).
   It did NOT fix the -O1 modules (3 struct constants survive, in phi/select form). Use -O0 IR from GNAT-LLVM.
   Source-level alternative (not tested): avoid subprograms with scalar `out` parameters / record results on the
   checked path - return one scalar, or pass results through `access`/by-reference parameters.
3. **`unordered` atomic ordering** (what GNAT-LLVM emits for __atomic model 0) is accepted and mapped to Relaxed
   (lli/Runtime/Execution.cpp ordering table); the `-mono` rewritten modules gave identical results.
4. No Ada runtime symbols were reached in these modules (built with checks suppressed, no gnatbind/libgnat).

Full command:

    ./genmc-run.sh bash -c './ada-ir-to-genmc.sh gnatllvm/ir/ring_ok-O0.posix.bc /tmp/r.bc main,ring_owner,ring_thief &&
                            genmc -rc11 --disable-estimation --extra-input=genmc-shim.c /tmp/r.bc'

Note: the modules I tested were the first snapshot of `gnatllvm/ir/` (`<variant>-O<n>.bc`, POSIX-importing harness, struct-returning
`ring__get`/`ring__grab`). The GNAT-LLVM side has since renamed those to `<variant>-O<n>.posix.bc` and added `.genmc.bc` builds that
import the `__VERIFIER_*` names directly; see `gnatllvm/genmc-matrix.txt` for its own runs. The shim + opt route above was re-run on
`ring_ok-O0.posix.bc` (OK, 489 exec) and `ring_bug_relaxed-O0.posix.bc` (assertion, 6 exec). My prepared copies are in `ada-genmc-ready/`.
