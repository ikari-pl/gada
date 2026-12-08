# GenMC half of the spike - results

## Build

- GenMC 0.20.0, upstream commit fab5bba (2026-10-31), built from source in Docker (`Dockerfile.genmc`, Debian trixie, g++ 14, linux/arm64).
- Built cleanly, no patches, against **LLVM 21.1.8** (primary, matches GNAT-LLVM), and also 19.1.7 and 22.1.8. Build ~1-2 min each on 10 cores.
  CMAKE_BUILD_TYPE=Release (the "RelWithDebInfo" in `genmc --version` is the build mode of the apt LLVM, not of GenMC).
- GenMC's own test driver (`scripts/fast-driver.sh`, rc11+imm+arm8 over tests/correct and tests/wrong) on the LLVM 21 image:
  exit 0, "Testing proceeded as expected", 230 s. Not run on the 19/22 images. `ctest -R fast-driver` finds nothing unless
  configured with `-DBUILD_TESTS=ON` (the Dockerfile does not), so the driver script was run directly.

## Files here

| file | what |
|---|---|
| `Dockerfile.genmc` | `docker build --build-arg LLVM_VER=21 -t genmc-spike:llvm21 -f Dockerfile.genmc .` |
| `genmc-run.sh` | runs a command in the image with this folder mounted at /shared |
| `GENMC_INTERFACE.md` | how GenMC is driven: inputs, threads, atomics, externals, models, pitfalls |
| `genmc-shim.c` | pthread_create / pthread_join / __assert_fail -> GenMC intrinsics, for pre-built IR (`--extra-input=`) |
| `ada-ir-to-genmc.sh` | opt pipeline that removes struct constants from GNAT-LLVM -O0 IR |
| `c-ring/ring.c` | C11 work-stealing ring (Go runq style) + harness; bug variants via -D |
| `c-ring/run-all.sh`, `c-ring/run-all.llvm21.out` | the matrix below and its raw output |
| `c-ring/split-harness.c`, `split-ops.c` | tiny example of C harness + separately compiled IR via --extra-input |
| `ada-genmc-ready/*.inl.bc`, `run.llvm21.out` | the other side's Ada modules after `ada-ir-to-genmc.sh`, and GenMC's verdicts |

## C baseline (`c-ring/ring.c`, LLVM 21 image, `--disable-estimation`)

head/tail `_Atomic uint32_t`; put = slot store (relaxed atomic) then tail release-store; get = CAS on head; grab = steal half, CAS on head.
Harness: owner puts NITEMS and pops OWNER_POPS, each thief does one grab, main joins, drains, asserts every item taken exactly once.

Correct version - verified under every model:

| config | rc11 | imm | arm8 | tso | sc |
|---|---|---|---|---|---|
| 1 thief, 3 items, cap 2 | 7 exec / 0.02 s | 7 / 0.02 s | 7 / 0.02 s | 7 / 0.02 s | 7 / 0.03 s |
| 2 thieves, 3 items, cap 2 | 45 / 0.04 s | 45 / 0.06 s | 45 / 0.06 s | 45 / 0.04 s | 45 / 0.04 s |
| 2 thieves, 4 items, cap 2, 2 pops | 85 / 0.07 s | 85 / 0.13 s | 85 / 0.12 s | 85 / 0.07 s | 85 / 0.07 s |
| 2 thieves, 4 items, cap 4, 2 pops | 85 / 0.07 s | 85 / 0.12 s | 85 / 0.10 s | 85 / 0.09 s | 85 / 0.07 s |
| 3 thieves, 4 items, cap 4, 2 pops | 667 / 0.80 s (5968 blocked) | - | - | - | - |

("exec" = complete executions explored; blocked executions, 7 to 434 in the first four rows, are failed-CAS retries cut by spin-assume.)

Buggy variants (1 thief, 3 items, cap 2) - all stop at the first error, 1 execution, 0.02 s, exit code 42:

| variant | rc11 | imm | arm8 | tso | sc |
|---|---|---|---|---|---|
| BUG_TAIL_FIRST (tail published before slot write) | assertion `thief_got != NULL` | same | same | same | same |
| BUG_TAIL_RELAXED (tail store relaxed) | **assertion** | **assertion** | **assertion** | OK (7 exec) | OK (7 exec) |
| BUG_POP_NO_CAS (load/store instead of CAS on head) | "Unordered writes" (stop) | assertion `seen[i] == 1` | assertion | "Unordered writes" | "Unordered writes" |
| BUG_GRAB_NO_RECHECK (thief stores head, no CAS) | "Unordered writes"; with `-disable-ipr`: assertion `seen[i] == 1` | assertion | assertion | "Unordered writes" | "Unordered writes" |
| PLAIN_SLOTS (non-atomic slots, as in Go's source) | "Non-atomic race" | race | **OK (4 exec)** | race | race |

BUG_TAIL_RELAXED is the key row: correct under SC and TSO, wrong only under weak memory, and GenMC finds it under rc11/imm/arm8.
On the LLVM 22 image BUG_POP_NO_CAS/rc11 reported the assertion instead of "Unordered writes" (different exploration order); every buggy variant was flagged on both.

## Ada modules from the GNAT-LLVM side (bonus - went further than asked)

`gnatllvm/ir/<variant>-O0.bc` (first snapshot; now named `-O0.posix.bc`) -> `ada-ir-to-genmc.sh` -> `genmc --extra-input=genmc-shim.c` (2 thieves in their harness):

| variant | rc11 | imm | arm8 | tso | sc |
|---|---|---|---|---|---|
| ring_ok | OK, 489 exec, 0.10 s | OK 489, 0.22 s | OK 481, 0.19 s | OK 485 | OK 477 |
| ring_ok_casacq | OK 489 | OK 489 | OK 481 | OK 485 | OK 477 |
| ring_std | OK 477, 0.11 s | OK 477 | OK 477 | OK 477 | OK 477 |
| ring_bug_publish | assertion "taken once" (5 exec, 0.03 s) | same | same | same | same |
| ring_bug_relaxed | **assertion** (6 exec) | **assertion** | **assertion** | OK 485 | OK 477 |

Without the two fixes every Ada module fails before exploring anything (unknown `pthread_create`, then
"Constant unimplemented for type %ring__get_RET"). -O1/-O2 Ada IR still fails after the opt pipeline. See GENMC_INTERFACE.md addendum.

## Not verified

- IMM/ARMv8 results are GenMC's models applied to source-level IR, not to the generated machine code.
- GenMC behaviour with Ada runtime features: tasks, protected objects, exceptions, secondary stack, elaboration, runtime checks that fire.
- Whether the opt pipeline in `ada-ir-to-genmc.sh` can change weak-memory behaviour (it only inlines and does scalar cleanups, and the
  atomic instruction mix was unchanged, but this was not checked instruction by instruction).
- Why PLAIN_SLOTS passes under -arm8 with fewer executions; larger configurations (more thieves/items) and `-nthreads`.
- 32-bit or big-endian IR; Ada IR with debug info (their modules have none, so traces show no variable names or Ada line numbers).
- The Ada sources themselves were not reviewed; I only ran the IR.
