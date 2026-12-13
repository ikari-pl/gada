# Model-checking spike: an Ada ring under GenMC (2026-12-08)

A feasibility spike for ADR-0014, item 2, kept for its results and
notes. The maintained check is one directory up (`../README.md`,
`make modelcheck`); nothing here runs in `make test` or CI.

**Result.** GenMC 0.20.0 checks a work-stealing ring written in Ada.
GNAT-LLVM compiles the Ada to LLVM 21 bitcode and GenMC explores it
under RC11, IMM, ARMv8, TSO and SC. The correct ring passes (about 490
executions, 0.1 s). Two seeded bugs are reported, one of which fails
only under the weak models.

**Read first.** `RESULTS_GENMC.md`, `RESULTS_GNATLLVM.md`,
`GENMC_INTERFACE.md`.

**Layout.**
- `Dockerfile.genmc`, `genmc-run.sh` — GenMC built against LLVM 21.
- `gnatllvm/Dockerfile` — GNAT-LLVM (compiler only; its Ada runtime
  library does not build in this image and is not needed).
- `gnatllvm/ada/` — the ring (`src_intrinsics`, GCC atomics with
  explicit orderings; `src_std`, Ada 2022 standard atomics), the
  harness, and the two platform bodies (`os_genmc`, `os_posix`).
- `c-ring/` — the same ring in C, as a baseline for the tool.

**Rules the spike found for code that is to be checked.**
- No Ada runtime: see `gnatllvm/ada/gnat.adc`. Any call GenMC does not
  know is an error.
- Threads and assertions are GenMC's own (`__VERIFIER_thread_create`,
  `__VERIFIER_assert_fail`), behind a platform package.
- No scalar `out` parameters: GNAT-LLVM returns them in a struct that
  GenMC cannot interpret.
- Give a compare-and-swap an `Acquire` failure order. GNAT-LLVM turns
  a `Relaxed` one into `seq_cst` on both sides, so the checked code
  would be stronger than the shipped code.

**What a pass does not show.** The bitcode comes from GNAT-LLVM; the
shipped runtime is compiled by GCC. A pass covers the algorithm and
the orderings written in the source, not GCC's code generation.
