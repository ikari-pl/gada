# Model checking the scheduler's lock-free code

`make modelcheck` explores the runtime's lock-free code with
[GenMC](https://github.com/MPI-SWS/genmc), a model checker that tries
every behaviour a weak memory model allows, not only the interleavings
a stress test happens to hit. ADR-0014, item 2 requires a pass before
such code merges.

## What is checked

| Harness | Code under test | Property |
|---|---|---|
| `src/ring_check.adb` | `Gada.Async.Run_Ring` | with an owner and two thieves at work, every item is taken exactly once |
| `src/park_check.adb` | `Gada.Async.Park_Word` | a goroutine that parks is queued exactly once, by one party, and never before its context is saved |
| `src/lock_check.adb` | `Gada.Async.Locks` | three threads never hold the lock together, and none is left asleep |
| `src/idle_check.adb` | `Gada.Async.Idle` | work queued while a worker goes to sleep is not left with the worker asleep |

Each harness runs under the RC11, IMM and ARMv8 models, with
`-check-liveness`, so that a thread which can be left waiting for ever
is an error like any other. After the pass,
`check.sh` plants known bugs in a copy of the source (the lines marked
`--  modelcheck:` in the runtime) and requires GenMC to report each
one. A mutation that no longer applies fails the run.

## How it works

1. GNAT-LLVM compiles the harness and the package under test to LLVM
   bitcode. The package is the runtime's own source, not a copy.
2. `check.sh` fails if the bitcode refers to anything but GenMC's
   intrinsics (`__VERIFIER_*`).
3. GenMC interprets the bitcode and explores its executions.

Both tools live in one container image, `gada-modelcheck`
(`Dockerfile`), which `run.sh` builds on first use. That takes about
ten minutes; a run after that takes seconds.

## Models

A harness may not call the kernel, so two packages have bodies made
for the checker, chosen per harness by the search path given to
`compile` in `check.sh`:

- `src/model/gada-async-futex.adb` replaces the futex. `Wait` blocks
  until a wake-up is counted for its word, not merely until the word
  changes, so that a missing `Wake` is noticed.
- `src/model_lock/gada-async-locks.adb` is a spin lock, for harnesses
  that take a lock but are not about it. The real lock has
  `lock_check`.

## What GenMC needs from a harness

Three things cost a day to find out (GenMC 0.20.0). Each is explained
where it is worked around.

- **Nested loops confuse the liveness check.** GenMC decides at the
  head of a loop whether the last iteration did anything, and tracks
  one loop per thread: the one entered last. A wait loop inside
  another loop can make the outer one look idle, and a thread that
  was woken is then reported as asleep for ever. See `Woken` in the
  futex model.
- **A failed compare-and-swap in a spin loop looks like progress.** It
  writes what it found into a local. The thread then spins inside one
  execution without end. Use an exchange. See the lock model.
- **Executions multiply fast.** One worker and one producer in
  `idle_check` make 11 executions; two workers did not finish in 400 s.

## Rules for code that is to be checked

- **No Ada runtime.** `gnat.adc` restricts exceptions, the secondary
  stack, elaboration code, finalization, tasking and allocators, and
  suppresses checks. GenMC stops at any call it does not know.
- **Threads and failure reports come from `MC_Platform`**, which wraps
  GenMC's own.
- **No scalar `out` parameters.** GNAT-LLVM returns them in a struct
  that GenMC cannot interpret. Return one scalar, or pass by reference.
- **Orderings come from `Gada.Async.Atomics`, as static constants.**
- **A compare-and-swap takes `Acquire` or stronger on failure.**
  GNAT-LLVM turns `Relaxed` there into `Seq_Cst` on both sides, so the
  checked code would be stronger than the shipped code.
- **Loops end.** A retry loop around a compare-and-swap is recognised;
  any other unbounded loop is not.
- **Keep a harness small.** Two or three threads and a handful of
  operations; the number of executions grows fast.

## What a pass does not show

- The bitcode comes from GNAT-LLVM. The shipped runtime is compiled by
  GCC. A pass covers the algorithm and the orderings written in the
  source, not GCC's code generation.
- The properties are the ones the harness asserts, for the thread
  counts and sizes it uses.
- ARMv8 alone misses races on plain (non-atomic) shared variables;
  that is why RC11 and IMM run too.

## What is not checked

- **The idle protocol with more than one worker.** `idle_check` has one
  worker, which shows the race the two barriers in `Gada.Async.Idle`
  exist for. The rule that one searcher is enough, and the chain of
  wake-ups from a searcher that finds work, need two workers to show,
  and that exploration does not finish. Those rules rest on
  `runtime/tests/idle_suite.adb` and the scheduler's stress tests.
- **How the scheduler uses these packages.** The worker's loop around
  `Gada.Async.Idle` is in `Gada.Async.Scheduler`, which calls the Ada
  runtime and cannot be compiled for GenMC. `idle_check` follows the
  loop given in the spec of `Gada.Async.Idle`; the scheduler must too.
- **The fence mutations under ARMv8.** They pass there, correctly: the
  architecture orders a release store before a later acquire load.

## Adding a check

Write `src/<name>_check.adb` exporting `main`, add a `compile` and a
`must_pass` line to `check.sh`, and at least one mutation with
`must_fail`. Add a row to the table above and the package's files to
the path lists in `.github/workflows/modelcheck.yml`.

`spike/` holds the feasibility study of 2026-12-08 that this grew
from: the same ring in C, the results under each model, and notes on
GenMC's interface and on what GNAT-LLVM emits.
