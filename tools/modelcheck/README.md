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

Each harness runs under the RC11, IMM and ARMv8 models. After the pass,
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

## Adding a check

Write `src/<name>_check.adb` exporting `main`, add a `compile` and a
`must_pass` line to `check.sh`, and at least one mutation with
`must_fail`. Add a row to the table above.

`spike/` holds the feasibility study of 2026-12-08 that this grew
from: the same ring in C, the results under each model, and notes on
GenMC's interface and on what GNAT-LLVM emits.
