# GNAT-LLVM half of the GenMC spike - results (2026-12-08)

**Result: works.** GNAT-LLVM built against LLVM 21.1.2, an Ada work-stealing ring compiles to
runtime-free LLVM bitcode, and GenMC 0.20.0 (`genmc-spike:llvm21`, RC11) verifies the correct
ring and finds both seeded bugs in the Ada-originated bitcode. Three things needed working around
(see "Gotchas").

## Files (all under `gnatllvm/`)
- `Dockerfile` - image `gnat-llvm-spike:21`: Ubuntu 25.10, distro LLVM/clang 21.1.2, bootstrap GNAT 15.2.
  Build: `docker build -t gnat-llvm-spike:21 gnatllvm/` (about 3 min on 10 cores).
- `ada/` - sources. `src/` harness + Platform spec, `src_intrinsics/` ring on `__atomic_*_4`
  intrinsics, `src_std/` ring on Ada 2022 `Atomic` + `System.Atomic_Operations.Exchange`,
  `cfg_ok` / `cfg_ok_casacq` / `cfg_bug_publish` / `cfg_bug_relaxed` (one `ring_config.ads` each),
  `os_genmc/` and `os_posix/` Platform bodies, `gnat.adc` restrictions, `build.sh`.
  Rebuild everything: `docker run --rm -v "$PWD/gnatllvm/ada":/work -w /work gnat-llvm-spike:21 ./build.sh`
  (writes `ada/out/`; `ir/` is a copy of that minus the native executables).
- `ir/<variant>-O{0,1,2}.genmc.{bc,ll}` - whole program for GenMC (calls `__VERIFIER_*`).
  `...genmc-mono.{bc,ll}` - same with `unordered` rewritten to `monotonic` (not needed, see below).
  `ir/<variant>-O{0,1,2}.posix.{bc,ll}` - same program against pthreads / `__assert_fail`.
  `ir/undefined-*.txt` - undefined symbols per module.
- `run-genmc.sh` - runs GenMC over the whole matrix; `genmc-matrix.txt` is its output.

Core commands (inside the image): `llvm-gcc -c -emit-llvm -O1 -gnat2022 -gnatec=gnat.adc -I... x.adb`
gives `x.bc` (`-S -emit-llvm` gives `x.ll`; do not pass `-o x.bc`, llvm-gnat1 rejects the extension),
then `llvm-link harness.bc ring.bc platform.bc -o prog.bc`, then `genmc -rc11 prog.bc`.

## What was built
- GNAT-LLVM commit 3674c2c9 (2026-12-03), llvm-bindings 1d30e6a8, GNAT front end from GCC master
  ea66397d (gcc-mirror), LLVM 21.1.2. Compiler and tools built (`llvm-gcc`, `llvm-gnat1`,
  `llvm-gnatmake`, `llvm-gnatbind`, ...).
- **The Ada runtime library did NOT build** (`make gnatlib-automated` fails compiling the GCC-master
  runtime: `a-sttebu.ads:79` type errors, `s-putima.ads` semantic errors). The runtime *sources*
  (`adainclude`) are in place, which is all this spike needs; anything needing `libgnat` (tasking,
  exceptions, Text_IO, secondary stack) is untested and currently unbuildable in this image.
- Two source fixes were needed and are in the Dockerfile: GNAT-LLVM master (9fa750ab) is ahead of
  GCC master (`Record_Size_Depends_On_Discriminant` undefined) so the previous commit is pinned;
  GCC-master `gnatlink.adb` does not compile with the GNAT 15 bootstrap (one-line sed).

## IR findings (variant A, `__atomic_*_4` intrinsics imported with `pragma Import (Intrinsic)`)
- All atomic operations are real LLVM instructions, no libatomic / library calls:
  `load atomic volatile i32`, `store atomic volatile i32`, `cmpxchg`. Always `volatile`.
- Orderings: Acquire -> `acquire`, Release -> `release`, Seq_Cst -> `seq_cst`.
  **Relaxed (model 0) -> `unordered`, not `monotonic`** (GNAT-LLVM `gnatllvm-builtins.adb`,
  `Memory_Order`; it never emits `monotonic`). GenMC shows these as `Rrlx`/`Wrlx`, i.e. treats them
  as relaxed, so results are the same with and without the `-mono` rewrite.
- **`cmpxchg` with a Relaxed success or failure order is silently emitted as `seq_cst seq_cst`**
  (same file: `unordered` is illegal on cmpxchg, so it upgrades both). Asking for
  (Release, Relaxed) as Go's CasRel does gives `cmpxchg ... seq_cst seq_cst`; asking for
  (Release, Acquire) gives `cmpxchg ... release acquire` (variant `ring_ok_casacq`). So the checked
  IR can be *stronger* than what GCC-built Ada runs; write the failure order as Acquire.
  Non-static model arguments also become `seq_cst`.
- `-O0` has `ptrtoint`/`inttoptr` round trips for every `X'Address` (32 of them); GenMC coped.
  `-O1`/`-O2` have none.
- Undefined symbols, complete list: `__VERIFIER_assert_fail`, `__VERIFIER_thread_create`,
  `__VERIFIER_thread_join` (genmc build) or `__assert_fail`, `pthread_create`, `pthread_join`
  (posix build). **No Ada runtime symbol at all**; native link is `clang -pthread *.o`, no gnatbind,
  `ldd` shows only libc.
- No elaboration code: no `llvm.global_ctors`, no `*___elabs`/`*_E`; globals are static
  initialisers (`zeroinitializer`, string constants). `No_Elaboration_Code` is enforced: a
  `"..." & (1 .. 3 => NUL)` constant was rejected until rewritten as a static concatenation.
- Leftovers that are never called: type init procs `ring__ring_tIP`, `ring__Tslots_tBIP`,
  `harness__Ttally_tBIP` (they use `llvm.invariant.start`). `-O0` also has one `llvm.memset`
  (the `Batch.all := (others => 0)`); GenMC prints "Cannot promote memset() ... Skipping" and goes on.
- `System.Address` parameters are emitted as `i64`, access types as `ptr`; the C imports use access
  types so the signatures are `ptr`.

## Variant B (Ada 2022 standard atomics)
`type A32 is new Unsigned_32 with Atomic` + `System.Atomic_Operations.Exchange`: plain reads/writes
become `load/store atomic volatile ... seq_cst`, `Atomic_Compare_And_Exchange` is inlined to
`cmpxchg ... seq_cst seq_cst`. No library call, no runtime symbol, but **no way to request an
ordering**: everything is seq_cst, and there are about 2-4x more atomic accesses (every read of an
Atomic object, 17-21 loads against 8-10). Fine for checking an algorithm under SC-strength
atomics, useless for checking release/acquire reasoning.

## GenMC runs (`genmc -rc11 --disable-estimation`, image `genmc-spike:llvm21`, .bc input)
| variant | O0 | O1 | O2 |
|---|---|---|---|
| ring_ok (intrinsics) | no errors, 465 execs | no errors, 489 | no errors, 489 |
| ring_ok_casacq | no errors, 465 | no errors, 489 | no errors, 489 |
| ring_std (Ada 2022 atomics) | no errors, 477 | no errors, 477 | no errors, 477 |
| ring_bug_publish (tail before slot) | assertion violation | assertion violation | assertion violation |
| ring_bug_relaxed (relaxed tail store/load) | assertion violation | assertion violation | assertion violation |

`ring_bug_relaxed` is a weak-memory-only bug: the same bitcode reports no errors under `-sc` and
`-tso` (477 / 485 executions) and fails under `-rc11`. Config: capacity 2, 3 items, owner pushes 3
and pops 1, 2 thieves grab once each, main drains and checks each item was taken exactly once.

## Gotchas found on the way
1. **GenMC does not know `pthread_create`/`pthread_join`/`__assert_fail` as external functions**
   ("Tried to execute an unknown external function: pthread_create"); its own `pthread.h`/`assert.h`
   inline them to `__VERIFIER_thread_create`, `__VERIFIER_thread_join`, `__VERIFIER_assert_fail`.
   Ada must import those directly (done in `os_genmc/platform.adb`) or link a C shim compiled with
   GenMC's headers.
2. **Ada `out` scalar parameters break GenMC.** GNAT-LLVM returns them in an LLVM struct
   (`%ring__get_RET = type { i8, i32 }`) and GenMC aborts with "Constant unimplemented for type",
   at every optimisation level. The ring API was changed to return a scalar (0 = empty) and to take
   the batch through an access parameter. Any code under check has to avoid `out`/`in out` scalars
   on non-inlined subprograms, or be post-processed.
3. Relaxed/CAS ordering mapping above.

## Native sanity check
Linux arm64 executables built by GNAT-LLVM (`*.posix.exe`), 3000 runs each at -O0 and -O2: 0
failures for every variant, *including both buggy ones* (the windows are too narrow to hit by
running), so native running confirms the harness passes on the correct ring but says nothing about
whether it can fail; the GenMC runs are what show that.

## Not verified
- Anything that needs the Ada runtime (runtime library does not build in this image).
- Plain GNAT (GCC) build of the same sources; host macOS GNAT failed on an unrelated assembler flag.
- Capacity 4, more items/thieves, or thieves stealing into their own ring (they steal into a local batch).
- Slots are relaxed atomics, not plain memory as in Go; the plain-slot data race was not tried from Ada.
- Whether `unordered` is treated as relaxed by GenMC in every code path (only observed in traces and
  by identical results with the `monotonic` rewrite).
- LLVM 19/22 GenMC images; only the llvm21 image was used.
- GCC's own Ada front end has no route to LLVM IR; GNAT-LLVM is the only route and it worked.
