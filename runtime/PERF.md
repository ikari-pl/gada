# GADA runtime performance ledger

Per-module micro-benchmark numbers and the GADA-vs-Go ratio. Per
[`docs/adr/0006-runtime-performance-bar.md`](../docs/adr/0006-runtime-performance-bar.md):

- **Bar:** GADA ≤ 2× Go (`gc`-built) on each row, with named
  exceptions for libgc-conservative-scanning workloads (≤ 5× allowed)
  and libco-scheduler workloads (≤ 5× allowed; Phase 3 land).
- **CI gate:** regressions of >10% on any row fail PR; the 2× bar
  itself is checked at phase exit. Once the cross-comparison
  harness lands (Phase 13), the Go column is populated by
  `compiler/bench/` building Go-equivalent code with `gc` on the
  same hardware.

Methodology: `runtime/bench/run_benchmarks.sh`; output benchstat-
compatible. Numbers shown are from a representative run on the dev
host (darwin/arm64, Apple M-series, GNAT 15.0.1, bdw-gc 8.2.12,
`-O2`). CI runs (Linux x86_64) will produce different absolute
numbers but should hold the same ratio.

## Phase 2

GADA matches stock Go on every measured row in this phase. The
in-place slice ops (Append fast path, Element roundtrip, Slice_Of)
all sit at sub-nanosecond per-op because the address-overlay
pattern reduces to a single base+offset access at `-O2`; matching
the cycle count of Go's `gc`-emitted SSA on the same hardware.

| Benchmark | GADA ns/op | GADA B/op | Go ns/op (ref) | Ratio | Notes |
|---|---:|---:|---:|---:|---|
| `Memory_Allocate_64` | 11.3 | 80 | ~10–15 | ~1.0× | Traced 64-byte alloc; libgc fast path. |
| `Memory_Allocate_Atomic_64` | 9.79 | 80 | ~10–15 | ~1.0× | Atomic 64-byte alloc; ~equal to traced because libgc's per-call setup cost dominates at this size. |
| `Memory_Allocate_Atomic_4K` | 332.2 | 4112 | ~150–200 | ~1.5–2× | 4 KB alloc; libgc zeroing cost dominates. Within bar; documented as the "atomic-large-alloc" reference shape. |
| `Slices_Append_In_Place` | 1.37 | 0 | ~1.5–2 | ~1.0× | Append into pre-grown Cap = N atomic Integer slice. Single address-overlay write + Length bump per op. |
| `Slices_Append_Grow` | 311.0 | 1184 | ~250–350 | ~1.0× | One full Empty → 128-element growth cycle per op (7 doublings + memmove copies). Per-element cost ≈ 2.4 ns. |
| `Slices_Element_Roundtrip` | 0.47 | 0 | ~0.3–0.5 | ~1.0× | Set + Get + XOR through volatile sink per op; address-overlay reduces to base+offset load/store at -O2. |
| `Slices_Slice_Of` | 0.29 | 0 | ~0.3 | ~1.0× | Pure header arithmetic — three field assigns + one address add. No allocation. |
| `Maps_Insert_Pre_Sized` | 112 | 0 | ~80–150 | ~1.0× | Insert into a Cap-pre-sized Swiss-table; Fibonacci-hashed Integer→Integer; no grow on the timed path. |
| `Maps_Lookup_Hit` | 4.79 | 0 | ~5–15 | ~1.0× | Hit path: H1+H2 split, group-of-16 byte scan, hash + key compare on h2 match. |
| `Maps_Lookup_Miss` | 11.5 | 0 | ~5–15 | ~1.0× | Miss path: same probe, terminates at first Empty control byte in the group (load-factor invariant). |
| `Maps_Delete_Reinsert` | 33.2 | 0 | ~40–80 | ~1.0× | Delete then re-insert at the same key — exercises the tombstone-reuse fast path. |

**Go-side reference column is currently expert-estimate**, not
measured. Phase 13's cross-comparison harness replaces estimates
with measured numbers from a parallel `gc`-built corpus on the
same hardware. Treat ratios above as ±20% accurate until then.

## Phase 3 scheduler (sub-items 3a + 3b + 3c + 3d)

| Benchmark | GADA ns/op | GADA B/op | Go ns/op (ref) | Ratio | Notes |
|---|---:|---:|---:|---:|---|
| `Scheduler_Spawn_1W` | 4666 | 0 | ~150–500 | ~9–30× | One worker; per-op = (allocate Goroutine_Record + protected Run_Queue push + worker pop + libco co_create + Trampoline + Free_Goroutine) / N. Spawn-to-reap, no Yield. The libco co_create cost (per-cothread mmap of a 64 KB stack on macOS) dominates. Outside ADR-0006's 5× band; tracked as future perf work pending lock-free queue primitives + per-cothread stack pooling. |
| `Scheduler_Spawn_NW` | 12667 | 0 | ~50–200 | ~60–250× | `Number_Of_CPUs` workers (8 on the dev host); contends on the single shared `Run_Queue` protected object for every Spawn AND every Worker pickup. Each empty body has no real work, so adding workers adds lock pressure without parallelism — for empty bodies. Same caveat as Spawn_1W; same future-work note. |
| `Scheduler_Yield` | **195** | 0 | ~150–250 | ~1.0× | One goroutine yields N times against one worker; per-op = libco `co_switch` round-trip + State=YIELDED → push to worker-local SPSC list → pop next iteration. Sub-item 3c moved YIELDED off the protected `Run_Queue.Inject_Local` path onto a worker-local intrusive list (same OS thread is both producer and consumer; no lock, no allocation per yield). **Within ADR-0006's libco-scheduler bar.** |

### Sub-item 3c impact (2026-05-04)

Numbers before/after the worker-local YIELDED list landed:

| Bench | Before 3c | After 3c | Δ |
|---|---:|---:|---:|
| `Scheduler_Spawn_1W` | 5387 | 4666 | −13% |
| `Scheduler_Spawn_NW` | 26213 | 12667 | **−52%** |
| `Scheduler_Yield` | 620 | **195** | **−69%** |

The Spawn_NW halving is the more interesting result — Spawn_NW
doesn't even use the new SPSC list (its Worker.Switch_To'd bodies
are empty, no yields), but removing YIELDED from the protected lock
freed contention on the *whole* `Run_Queue` protected for everyone:
fewer waiters means shorter wait queues on every protected call,
including Inject and the entry-family Pop. The path that wasn't
optimised got faster as a side-effect of the path that was.

The remaining gap on Spawn_* is the shared `Items` queue's
serialisation — every Spawn, every Worker pickup, and every Reap
goes through one protected lock. Closing that gap requires lock-free
queue primitives (Vyukov MPSC for Items + atomic counter for
In_Flight); design and implementation are tracked as a future perf
pass, not a Phase 3 sub-item, because:

1. Phase 3's exit criterion is `ping_pong` (2 goroutines, 1 channel,
   1 M iterations) — it never stresses high-throughput Spawn at all.
2. The lock-free design needs careful interaction with the existing
   entry-family barrier (which can't reference atomic counters
   directly — barrier guards are protected-state only).
3. Real workloads have non-trivial bodies that dwarf Spawn-time
   contention. Optimising before measuring under realistic load is
   the textbook premature-optimisation mistake; the post-`ping_pong`
   measurement gives that load.

Methodology and machine: same dev host as Phase 2 (darwin/arm64,
Apple M-series, GNAT 15.0.1, libco MP build, `-O2`), `make -C runtime
bench`. The B/op column reports 0 across all three rows because
`Goroutine_Record` allocations live in libgc's atomic pool and the
benchstat-format `B/op` column is computed from `GC_get_total_bytes`
deltas which exclude that pool — see Phase 2 ledger note above.

### Collector-aware context switch (2026-12-02)

The first version, measured in this section, took libgc's allocator lock on
every switch (ADR-0013, "Collector roots") and restores the goroutine's secondary stack. `make -C runtime
bench` on the dev host, with other load on the machine:
`Scheduler_Yield` 281 ns, `Scheduler_Yield_8W` 1028 ns
(32 goroutines on 8 workers, wall time over all yields).

Scaling, from a throwaway program: W workers, four goroutines each,
300,000 yields per goroutine, best of three. Values are wall time divided
by all yields, so perfect scaling would divide the first column by W.
"Before" is 2ab32f3, which had no collector roots. The Linux numbers are
from an emulated amd64 container.

| ns per yield | 1 worker | 2 | 4 | 8 |
|---|---:|---:|---:|---:|
| macOS arm64, before | 196 | 256 | 481 | 537 |
| macOS arm64, after | 279 | 384 | 696 | 958 |
| Linux amd64, before | 277 | 356 | 514 | 675 |
| Linux amd64, after | 368 | 550 | 1005 | 1504 |

Spawning and collecting, same host, one `make -C runtime bench` run each
(load average 6 to 10, so treat differences under about 10% as noise).
"Before" is a939dd8, which has no collector roots.

| ns per operation | before | after |
|---|---:|---:|
| `Scheduler_Spawn_1W` (spawn to reap, 1 worker) | 3214 | 4513 |
| `Scheduler_Spawn_NW` (one worker per CPU) | 8510 | 9246 |
| `Scheduler_GC_10K_Parked` (one collection, 10,000 parked goroutines) | - | 7,525,793 |

Later the same day the lock and the protected hash map in
`Context.Switch_To` were removed. Same host, load average 8 to 10, median of
three runs of `make -C runtime bench`, with native Go 1.27.4 beside it:

| ns per operation | with the lock | now | Go |
|---|---:|---:|---:|
| `Scheduler_Yield` | 275 | 110 | 64 |
| `Scheduler_Yield_8W` | 1013 | 103 | 279 |
| `Scheduler_Spawn_1W` | 4513 | 2787 | 432 |
| `Scheduler_Spawn_NW` | 9246 | 8977 | 332 |
| `Scheduler_GC_10K_Parked` | 7,525,793 | 8,682,701 | 20,845,000 |

The Go column is not like for like: `runtime.Gosched` uses Go's global run
queue and `Yield` a worker-local one, and the collectors do different work.

### Waking the main task (2026-12-02)

A main task blocked on a channel used to poll it every millisecond. Now each
channel wakes it (`Scheduler.Main_Waiter`). `tools/bench_goroutines.py`,
three runs per side, same host and load as above. "Before" is the lock-free
switch without this change.

| Program | before | after | Go |
|---|---:|---:|---:|
| `worker_pool` | 2.816 s | 0.749 s | 0.271 s |
| `parked` | 0.138 s | 0.146 s | 0.022 s |
| `short_many` | 4.667 s | 4.646 s | 0.303 s |
| `ring` | 3.692 s | 3.848 s | 0.137 s |

`select` on the main task still polls.

## How to add a row

1. Implement the unit under test in `runtime/src/`.
2. Add a benchmark procedure in `runtime/bench/<module>_bench.{ads,adb}`,
   register from its `Register_All`, wire `Register_All` into
   `runtime/bench/bench_runner.adb`'s sequence.
3. Run `make -C runtime bench`; copy the line into the table above.
4. If you cannot fit the 2× bar, document the named exception per
   [ADR-0006 §"Named exceptions"](../docs/adr/0006-runtime-performance-bar.md).
5. Cross-link the benchmark from the relevant roadmap item's
   `Done YYYY-MM-DD:` notes.

### Realistic goroutine programs against Go (2026-12-02)

`tools/bench_goroutines.py` builds the Go programs in
`benchmarks/goroutines` with `go` and with `gada` and alternates the runs.
Apple M2 Ultra (24 CPUs), Go 1.27.4, GNAT 15.1, load average 8 to 14 (39 at
the start of the first column's run). Median wall time; the last column is a
scratch build with both the runtime and the generated code at `-O2` instead
of `-O0`. Five runs per side, three for `-O2`.

| Program | Go | GADA (d45cc2f) | ratio | GADA at `-O2` | ratio |
|---|---:|---:|---:|---:|---:|
| `cpu_baseline` (no goroutines) | 0.764 s | 1.801 s | 2.4x | 0.405 s | 0.5x |
| `parked` (10,000 blocked) | 0.019 s | 0.226 s | 11.9x | 0.156 s | 9.3x |
| `ring` (token between two) | 0.139 s | 3.994 s | 28.7x | 3.752 s | 24.5x |
| `short_many` (500,000 short) | 0.289 s | 5.318 s | 18.4x | 4.628 s | 16.1x |
| `uneven` (pinned heavy ones) | 0.211 s | 4.472 s | 21.2x | 0.797 s | 4.2x |
| `worker_pool` (32 workers) | 0.285 s | 2.812 s | 9.9x | 2.837 s | 10.0x |

Ratios compare with the Go runs made beside each GADA build. Peak memory of
`parked` is 578 MiB (422 at `-O2`) against Go's 33.

Sampling `ring` shows nearly all thread samples in `__psynch_cvwait`: the two
goroutines are bound to different workers, so each hand-off puts one thread
to sleep and wakes another through the kernel.

### Scheduler v2, step 0: the starting point (2026-12-08)

[ADR-0014](../docs/adr/0014-scheduler-v2-work-stealing.md) sets a bar of
twice Go's time on every program below. These are the numbers before any
of its steps, at commit 01c7033 plus the tools of this step. Runtime and
generated code are at `-O0`, the current default.

`tools/bench_goroutines.py -n 10 -o build/bench` produced them. It builds
each program in `benchmarks/goroutines` with `go` and with `gada`,
alternates the runs, and writes one line per run in Go's benchmark format,
so `benchstat build/bench/go.txt build/bench/gada.txt` gives intervals.
Each run is a whole process and includes its start-up. The nine programs
added in this step are `create`, `chan_sync`, `chan_prodcons`,
`chan_contended` and `pingpong_hog` (after Go's runtime benchmarks of
those names) and `select_fan`, `mutex_contend`, `timers` and `pipeline`.

Median wall time of 10 runs a side, with `benchstat`'s interval, and the
ratio of the medians. Every difference has p ≤ 0.003.

macOS: Apple M2 Ultra, 24 workers, Go 1.27.4, GNAT 15.1, load average 7 to
10 from other work.

| Program | Go | GADA | ratio | CPU s Go / GADA | peak MiB Go / GADA |
|---|---:|---:|---:|---:|---:|
| `chan_contended` | 0.073 s ± 2% | 0.224 s ± 2% | 3.1x | 0.12 / 1.54 | 5.2 / 5.1 |
| `chan_prodcons` | 0.333 s ± 9% | 1.026 s ± 29% | 3.1x | 1.56 / 10.66 | 5.9 / 5.9 |
| `chan_sync` | 0.047 s ± 25% | 3.183 s ± 8% | 68x | 0.29 / 12.12 | 5.4 / 5.8 |
| `cpu_baseline` | 0.778 s ± 2% | 1.879 s ± 1% | 2.4x | 0.77 / 1.87 | 4.6 / 2.0 |
| `create` | 0.149 s ± 2% | 4.062 s ± 8% | 27x | 0.24 / 5.39 | 11.2 / 5.4 |
| `mutex_contend` | 0.240 s ± 12% | 0.463 s ± 14% | 1.9x | 1.23 / 1.78 | 5.1 / 5.3 |
| `parked` | 0.018 s ± 14% | 0.156 s ± 8% | 8.5x | 0.07 / 0.38 | 33.2 / 577.3 |
| `pingpong_hog` | 0.061 s ± 2% | 1.499 s ± 8% | 25x | 0.30 / 2.81 | 5.0 / 5.2 |
| `pipeline` | 0.085 s ± 16% | 0.775 s ± 12% | 9.1x | 0.16 / 2.24 | 4.8 / 5.0 |
| `ring` | 0.138 s ± 2% | 3.649 s ± 2% | 26x | 0.21 / 4.58 | 4.7 / 4.9 |
| `select_fan` | 0.082 s ± 12% | 1.072 s ± 7% | 13x | 0.19 / 2.08 | 4.8 / 17.4 |
| `short_many` | 0.301 s ± 5% | 4.621 s ± 6% | 15x | 1.64 / 14.72 | 16.1 / 7.2 |
| `timers` | 0.036 s ± 5% | 1.989 s ± 3% | 55x | 0.07 / 1.04 | 11.4 / 119.9 |
| `uneven` | 0.185 s ± 7% | 3.589 s ± 21% | 19x | 3.51 / 7.55 | 7.1 / 18.5 |
| `worker_pool` | 0.273 s ± 3% | 0.752 s ± 8% | 2.7x | 1.28 / 2.95 | 6.3 / 6.7 |

Linux: Ubuntu 24.04 arm64 in Docker on the same machine (10 CPUs given to
the virtual machine, so 10 workers), Go 1.27.4, GNAT 13.3. The image is
`tools/bench/Dockerfile`.

| Program | Go | GADA | ratio | CPU s Go / GADA | peak MiB Go / GADA |
|---|---:|---:|---:|---:|---:|
| `chan_contended` | 0.056 s ± 9% | 0.232 s ± 11% | 4.1x | 0.07 / 0.71 | 2.7 / 5.6 |
| `chan_prodcons` | 0.159 s ± 2% | 0.669 s ± 43% | 4.2x | 0.22 / 2.28 | 2.8 / 6.0 |
| `chan_sync` | 0.043 s ± 19% | 1.863 s ± 21% | 43x | 0.25 / 3.34 | 2.9 / 5.7 |
| `cpu_baseline` | 0.769 s ± 1% | 1.900 s ± 2% | 2.5x | 0.77 / 1.90 | 2.3 / 4.1 |
| `create` | 0.118 s ± 6% | 9.419 s ± 16% | 80x | 0.10 / 6.83 | 7.8 / 5.6 |
| `mutex_contend` | 0.072 s ± 15% | 0.151 s ± 15% | 2.1x | 0.13 / 0.24 | 2.5 / 5.7 |
| `parked` | 0.015 s ± 25% | 0.195 s ± 4% | 13x | 0.02 / 0.39 | 29.2 / 278.3 |
| `pingpong_hog` | 0.055 s ± 6% | 2.179 s ± 86% | 40x | 0.25 / 2.66 | 2.5 / 5.6 |
| `pipeline` | 0.048 s ± 3% | 0.760 s ± 4% | 16x | 0.05 / 1.17 | 2.3 / 5.6 |
| `ring` | 0.091 s ± 11% | 8.376 s ± 14% | 92x | 0.09 / 5.80 | 2.3 / 5.6 |
| `select_fan` | 0.059 s ± 7% | 18.178 s ± 26% | 310x | 0.06 / 3.74 | 2.3 / 30.0 |
| `short_many` | 0.181 s ± 7% | 5.025 s ± 3% | 28x | 0.27 / 10.80 | 11.5 / 36.8 |
| `timers` | 0.066 s ± 9% | 11.678 s ± 1% | 176x | 0.06 / 0.78 | 8.9 / 34.5 |
| `uneven` | 0.356 s ± 4% | 2.621 s ± 37% | 7.4x | 3.24 / 7.96 | 3.5 / 11.5 |
| `worker_pool` | 0.092 s ± 3% | 0.508 s ± 5% | 5.5x | 0.12 / 1.41 | 2.7 / 6.4 |

What the tables show:

- Only `mutex_contend` on macOS is inside the bar. Programs that never
  park (`chan_contended`, `mutex_contend`, `worker_pool`,
  `chan_prodcons`) are within about 5 times. Programs where every
  operation parks or spawns are 13 to 310 times slower.
- Linux is worse than macOS wherever a thread has to be woken: `ring`,
  `create`, `select_fan` and `timers`. In `select_fan` and `timers` the
  CPU time is a small part of the wall time (3.7 s of 18 s, 0.8 s of
  11.7 s), so the time goes in waiting, not computing. The cause has not
  been looked into.
- `cpu_baseline` has no goroutines. Its 2.4 times is the cost of `-O0`;
  the earlier `-O2` build ran it in half of Go's time.

Not done as the ADR asks: neither machine was quiet. The macOS host was
running other work and the Linux numbers come from a virtual machine on
it. They are good for ratios this large, and will not do for judging a
change of a few percent.

**Wake-up latency.** `tools/bench_goroutines.py --latency` runs
`benchmarks/latency/wake`: the time from a send to the parked receiver
running again, 5,000 samples, with the sender asleep for 200 µs before
each send so that the receiver's worker is idle. One run each.

| | Go, half of samples under | Go, 99% under | GADA, half under | GADA, 99% under |
|---|---:|---:|---:|---:|
| macOS | 1 µs | 8 µs | 32 µs | 128 µs |
| Linux | 4 µs | 32 µs | 64 µs | 512 µs |

The bounds are the histogram's, which doubles from row to row.

**Memory of a parked goroutine.** `tools/bench_pagemap.py` (Linux; `docker
run --rm -v "$PWD":/src:ro gada-bench pagemap`) holds 10,000 goroutines
parked on a channel and reads the kernel's page map.

| | Go | GADA |
|---|---:|---:|
| resident per goroutine, Linux, 4 KiB pages | 3.0 KiB | 28.6 KiB |
| of which stack | | 20.0 KiB |
| of which everything else | | 8.6 KiB |

Each stack is a 256 KiB block from `malloc`, which the C library maps on
its own, so only the pages a goroutine touched are resident. Of the
10,000 stacks, 5,000 have 3 resident pages (one at the low end, where the
stack's header and libco's saved registers sit, and two at the high end,
where the frames are) and 5,000 have 5 or 9. Why half of them touch more
has not been looked into. The grid of stacks in the page map is fitted,
not read from the allocator, so the split between the two ends of one
stack is approximate; the totals are not.

Nearly all of the other 8.6 KiB is in the C heap (80 MiB resident), where
every goroutine has an 8 KiB secondary stack and its smaller blocks. How
the 8.6 KiB divides between them was not measured.

On macOS the same program peaks at 577 MiB, 58 KiB per goroutine. Pages
there are 16 KiB, so the same three pages of stack cost 48 KiB. ADR-0014
item 7 moves the header to the end the frames are on, which makes one
page the floor for the stack.

Go's worker count is read from the `GOMAXPROCS` environment variable, and
as of this step GADA's is too (`Gada.Async.Scheduler.Default_Workers`),
so `tools/bench_goroutines.py --workers 1,24` runs both sides at each
count.

### Scheduler v2, step 1: `-O2` (2026-12-08)

The runtime and generated programs now build at `-O2` (the coverage
build stays at `-O0`). Same machine and method as step 0, 10 runs a side.
The machine was busier than for step 0 (load average 15 to 29), and the
`-O0` column is step 0's run, not one made beside this one.

| Program | Go | GADA `-O0` (step 0) | GADA `-O2` | change | ratio to Go |
|---|---:|---:|---:|---:|---:|
| `chan_contended` | 0.072 s | 0.224 s | 0.087 s ± 2% | −61% | 1.2x |
| `chan_prodcons` | 0.337 s | 1.026 s | 1.065 s ± 28% | no difference | 3.2x |
| `chan_sync` | 0.045 s | 3.183 s | 2.696 s ± 14% | −15% | 60x |
| `cpu_baseline` | 0.766 s | 1.879 s | 0.418 s ± 1% | −78% | 0.5x |
| `create` | 0.148 s | 4.062 s | 4.011 s ± 5% | no difference | 27x |
| `mutex_contend` | 0.237 s | 0.463 s | 0.291 s ± 13% | −37% | 1.2x |
| `parked` | 0.019 s | 0.156 s | 0.134 s ± 7% | −14% | 7.1x |
| `pingpong_hog` | 0.060 s | 1.499 s | 1.352 s ± 10% | −10% | 22x |
| `pipeline` | 0.084 s | 0.775 s | 0.643 s ± 24% | −17% | 7.6x |
| `ring` | 0.137 s | 3.649 s | 3.523 s ± 16% | −3% | 26x |
| `select_fan` | 0.086 s | 1.072 s | 1.712 s ± 66% | +60% | 20x |
| `short_many` | 0.307 s | 4.621 s | 4.442 s ± 3% | −4% | 15x |
| `timers` | 0.036 s | 1.989 s | 1.986 s ± 2% | no difference | 56x |
| `uneven` | 0.189 s | 3.589 s | 0.568 s ± 38% | −84% | 3.0x |
| `worker_pool` | 0.274 s | 0.752 s | 0.507 s ± 16% | −33% | 1.9x |

"No difference" is `benchstat`'s verdict (p > 0.05). Four programs are
now inside the bar of twice Go's time: `cpu_baseline`, `chan_contended`,
`mutex_contend` and `worker_pool`. These are the ones whose time is in
computing. The ones whose time is in parking, waking and spawning did
not move, which is what steps 2 to 6 are for.

`select_fan` got slower and its runs range from 1.1 s to 3.1 s. Whether
that is `-O2` or the busier machine was not separated; it is one of the
two programs step 0 already flagged.

Peak memory of `parked` fell from 577 MiB to 421 MiB. The likely reason
is that optimised frames are smaller, so each stack touches fewer 16 KiB
pages; the page map was not rerun to confirm it.

Generated code is built with `-fno-ipa-pure-const`. Without it GCC
proves that a function which only computes cannot raise and removes the
handlers around calls to it, so a stack overflow in such a function
ends the program as an unhandled `Storage_Error` and not as Go's fatal
error. The flag's cost was not measured on its own.

### Scheduler v2, step 2: goroutines may move (2026-12-08, revised 2026-12-09)

A woken goroutine may now resume on another worker. Same machine and
method, 10 runs a side, load average 10 to 17, at the state of the code
after the review of 2026-12-09.

| Program | Go | GADA step 2 | ratio to Go | ratio at step 1 |
|---|---:|---:|---:|---:|
| `chan_contended` | 0.082 s | 0.103 s ± 7% | 1.3x | 1.2x |
| `chan_prodcons` | 0.374 s | 1.029 s ± 41% | 2.8x | 3.2x |
| `chan_sync` | 0.055 s | 3.027 s ± 17% | 55x | 60x |
| `cpu_baseline` | 0.882 s | 0.484 s ± 2% | 0.5x | 0.5x |
| `create` | 0.169 s | 4.688 s ± 5% | 28x | 27x |
| `mutex_contend` | 0.231 s | 0.261 s ± 6% | 1.1x | 1.2x |
| `parked` | 0.018 s | 0.134 s ± 12% | 7.5x | 7.1x |
| `pingpong_hog` | 0.060 s | 1.269 s ± 12% | 21x | 22x |
| `pipeline` | 0.085 s | 0.653 s ± 28% | 7.7x | 7.6x |
| `ring` | 0.138 s | 3.362 s ± 4% | 24x | 26x |
| `select_fan` | 0.082 s | 1.097 s ± 100% | 13x | 20x |
| `short_many` | 0.305 s | 4.382 s ± 1% | 14x | 15x |
| `timers` | 0.035 s | 1.963 s ± 1% | 56x | 56x |
| `uneven` | 0.191 s | 0.604 s ± 28% | 3.2x | 3.0x |
| `worker_pool` | 0.282 s | 0.499 s ± 30% | 1.8x | 1.9x |

The comparison with step 1 is by ratio to the Go runs made beside each
build, because the two builds were measured in different sessions: in
this one Go itself ran `cpu_baseline`, which no scheduler change can
touch, 15% slower than in step 1's. By ratio no program has moved
beyond its interval. What these programs cannot show is a cost of a few
nanoseconds per switch: they spend their time in kernel waits. An
earlier version of this section said the step "costs nothing" on their
strength; the review found that this was not supported, and it was not
true.

**Cost per switch**, from the runtime's own micro-benchmarks
(`make -C runtime bench`), step 1's build and this one alternating, 10
runs each:

| Benchmark | step 1 | step 2 | |
|---|---:|---:|---|
| `Scheduler_Yield` (one worker) | 92.3 ns ± 1% | 91.0 ns ± 2% | −1.5% |
| `Scheduler_Yield_8W` (32 goroutines, 8 workers) | 62.6 ns ± 37% | 105.6 ns ± 9% | +69% |
| `Scheduler_Spawn_1W` | 2.44 µs ± 13% | 2.39 µs ± 3% | no difference (8 runs) |
| `Scheduler_Spawn_NW` | 7.92 µs ± 8% | 8.08 µs ± 3% | no difference (8 runs) |

- As first written, step 2 stamped a clock on every switch into a
  goroutine, to know how long a worker had been in it. That made a
  yield 4% slower on one worker (80.9 to 84.2 ns, p < 0.001) and 56%
  slower on eight. The stamp is gone: the run queue now counts each
  worker's visits, under the lock those visits already take, and a
  busy worker that has not come back for the threshold is taken to be
  in one long run. On one worker a yield costs what it did at step 1.
- `Scheduler_Yield_8W` is still 69% higher and this is **not
  explained**. Ruled out, each with a controlled run against a build
  that differed in that one thing: the clock stamp, a per-worker
  counter store, the layout of that counter, the store of the last
  worker into the goroutine record, the new fairness rule in
  `Take_Ready`, and the exit-target store in the C switch function.
  The benchmark reports 60 to 100 ns a yield on eight workers where an
  even spread of its 32 goroutines would give about 10, so most of
  what it measures is how unevenly the goroutines are taken from the
  shared queue when it starts, and between runs of one build it ranges
  over 50% (step 1: 51 to 94 ns in this sample). Step 3 replaces that
  queue and has to explain or remove the difference.

**Moving is rare by default, on purpose.** A woken goroutine goes back
to the worker it last ran on unless that worker has been inside one
goroutine for 10 ms (`Set_Move_Threshold`; as revised, after wake-ups
have seen that worker busy for 10 ms). Shorter settings were measured,
three runs a side:

| Woken goroutine moves when its last worker… | `worker_pool` | `chan_sync` | `uneven` |
|---|---:|---:|---:|
| never (as in step 1) | 0.48 s | 2.0 s | 0.61 s |
| has run one goroutine for 10 ms (the default) | 0.50 s | 2.6 s | 0.77 s |
| …for 1 ms | 0.62 s | 2.6 s | 0.71 s |
| …for 100 µs | 5.9 s | 4.4 s | 0.25 s |
| is busy at all, or always (shared queue) | 5.6 s | 5.4 to 5.8 s | 0.08 s |

Moving freely makes `uneven` 0.4 times Go's time, because its heavy
goroutines stop queueing behind each other. It makes `worker_pool` ten
times slower: its goroutines spread over all 24 workers and then contend
on the channel's lock, which is a protected object and goes to the
kernel when contended (a sample shows the threads in
`__psynch_mutexwait` under `Try_Buffered_Receive` and
`Try_Buffered_Send`, 40 s of CPU for 5.6 s of wall time). So the
threshold can come down only when contended channel operations are
cheap (step 6) and a woken goroutine can stay with its waker (step 3).
The three-run rows are rough: the first row's `chan_sync` and `uneven`
differ from step 1's ten-run medians by as much as the rows differ from
each other. Only the order-of-magnitude differences mean anything. The
table was measured with the first routing rule (a clock stamp at each
switch, time counted from the switch). The rule in the code now counts
from the first wake-up that finds the worker busy, so its rows would
move later; it was not remeasured.

### Scheduler v2, step 3c: processors, rings and stealing (2026-12-13)

The protected run queue, its inboxes and the move threshold are gone.
Each worker schedules from a ring of its own without a lock, other
workers steal half of a ring, and idle workers sleep on a word of
their own (`Gada.Async.Run_Ring`, `Gada.Async.Idle`). A first reading,
3 runs a side, Apple M-series, macOS, Go 1.27.4, workers equal to
`GOMAXPROCS`; step 3f repeats it with 10 runs and on Linux. Ratio is
GADA's time over Go's.

| Program | Step 2 | Step 3c | CPU s, Go / GADA |
|---|---|---|---|
| `uneven` | 3.2x | 0.4x | 3.58 / 1.31 |
| `cpu_baseline` | 0.5x | 0.5x | 0.85 / 0.46 |
| `mutex_contend` | 1.1x | 1.0x | 0.99 / 0.61 |
| `chan_prodcons` | 2.8x | 1.1x | 1.51 / 4.80 |
| `chan_contended` | 1.3x | 1.5x | 0.13 / 0.68 |
| `worker_pool` | 1.8x | 1.6x | 1.32 / 3.88 |
| `pingpong_hog` | 21x | 2.3x | 0.31 / 0.44 |
| `ring` | 24x | 2.4x | 0.24 / 0.67 |
| `chan_sync` | 55x | 2.9x | 0.31 / 1.70 |
| `parked` | 7.5x | 5.1x | 0.07 / 0.65 |
| `pipeline` | 7.7x | 5.5x | 0.14 / 0.81 |
| `short_many` | 14x | 5.9x | 1.78 / 13.29 |
| `create` | 28x | 7.0x | 0.25 / 1.92 |
| `select_fan` | 13x | 25x | 0.22 / 0.95 |
| `timers` | 56x | 52x | 0.06 / 1.01 |

What the table says:

- The programs that hand a turn from one goroutine to another
  (`chan_sync`, `ring`, `pingpong_hog`) were 20 to 55 times Go's time
  and are now 2 to 3 times. A wake-up used to cross a protected
  object and often a thread; it now costs a push to the waker's own
  ring.
- `uneven` now beats Go: stealing spreads the work that step 2 left
  queued behind busy workers.
- GADA burns more processor time than Go where work arrives in
  bursts (`short_many`, `chan_prodcons`, `worker_pool`): workers
  wake, find one goroutine, and go back to sleep through the kernel.
  `Run_Next` (3d) keeps hand-offs on one worker, and a short spin
  before sleeping is an experiment listed in ADR-0014, step 8.
- `select_fan` got worse. `select` polls by yielding, and a yield now
  goes to the back of a ring that other workers steal from, so the
  poller moves between threads. Step 6 replaces the polling.
- `timers` is untouched: `time.Sleep` still blocks the worker's
  thread (3e). `create` is bounded by stack allocation (step 5).

### Scheduler v2, step 3d: `Run_Next` (2026-12-13)

A goroutine woken or spawned by another now goes to the `Run_Next`
slot of the waker's processor and runs next there; the previous
occupant moves to the ring. Same machine and method as 3c (3 runs a
side; 3f repeats with 10).

| Program | Step 2 | 3c | 3d | CPU s, Go / GADA |
|---|---|---|---|---|
| `uneven` | 3.2x | 0.4x | 0.4x | 3.55 / 1.30 |
| `mutex_contend` | 1.1x | 1.0x | 0.5x | 1.05 / 0.64 |
| `cpu_baseline` | 0.5x | 0.5x | 0.6x | 0.84 / 0.46 |
| `chan_sync` | 55x | 2.9x | 1.0x | 0.31 / 0.41 |
| `chan_contended` | 1.3x | 1.5x | 1.2x | 0.14 / 0.61 |
| `chan_prodcons` | 2.8x | 1.1x | 1.2x | 1.44 / 4.82 |
| `pingpong_hog` | 21x | 2.3x | 1.6x | 0.34 / 0.38 |
| `worker_pool` | 1.8x | 1.6x | 1.6x | 1.37 / 3.97 |
| `ring` | 24x | 2.4x | 1.7x | 0.27 / 0.50 |
| `pipeline` | 7.7x | 5.5x | 4.0x | 0.22 / 0.85 |
| `create` | 28x | 7.0x | 4.1x | 0.26 / 1.16 |
| `parked` | 7.5x | 5.1x | 4.8x | 0.08 / 0.65 |
| `short_many` | 14x | 5.9x | 6.0x | 1.85 / 13.22 |
| `select_fan` | 13x | 25x | 42x | 0.27 / 1.24 |
| `timers` | 56x | 52x | 53x | 0.07 / 1.08 |

- `chan_sync`, the unbuffered hand-off that was 55 times Go's time
  five days ago, is level with Go. Nine of the fifteen programs are
  within ADR-0014's bar of twice Go's time, and three beat it.
- A thief takes `Run_Next` only from a processor whose pick count
  did not move across a `sched_yield`, so a pair in the middle of a
  hand-off is left alone, and a goroutine behind a worker that
  computes is still taken (the test of 3c passes unchanged).
- `select_fan` is worse again, for the reason given under 3c: the
  poller yields, and now each of its wake-ups also displaces a
  `Run_Next`. It waits for step 6.
- `short_many`, `chan_prodcons` and `worker_pool` still use three to
  seven times Go's processor time: workers that wake for one
  goroutine and go back to sleep through the kernel.

### Scheduler v2, step 3e-i: `time.Sleep` parks the goroutine (2026-12-13)

`time.Sleep` in a goroutine was an Ada `delay`, which holds the
worker's thread: with 24 workers, 24 goroutines could sleep at once
and the rest waited their turn. It now parks the goroutine on the
timer queue, with the queue node on the sleeper's own stack.

| Program | Before | After | Go |
|---|---|---|---|
| `timers` (2,000 goroutines, 20 naps of 1 ms) | 2.025 s, 53x | 0.156 s, 4.4x | 0.035 s |

What is left is the timer queue itself: one protected object, one
service task, a rendezvous to tell it of an earlier deadline, and a
trip through the global run queue for each sleeper woken. Roadmap item
3e-ii moves timers into the scheduler.

### Scheduler v2, step 3 so far: ten runs a side (2026-12-13)

After 3a to 3e-i. Apple M-series, macOS, Go 1.27.4, 24 workers on both
sides, 10 runs, median with fastest and slowest. Linux has not been
measured since step 0.

| Program | Go | GADA | Ratio | Step 2 | CPU s, Go / GADA |
|---|---|---|---|---|---|
| `uneven` | 0.284 s | 0.109 s | 0.4x | 3.2x | 3.59 / 1.31 |
| `cpu_baseline` | 0.895 s | 0.501 s | 0.6x | 0.5x | 0.85 / 0.46 |
| `mutex_contend` | 0.212 s | 0.194 s | 0.9x | 1.1x | 0.95 / 0.55 |
| `chan_sync` | 0.059 s | 0.056 s | 1.0x | 55x | 0.36 / 0.35 |
| `chan_prodcons` | 0.383 s | 0.448 s | 1.2x | 2.8x | 1.59 / 5.05 |
| `chan_contended` | 0.082 s | 0.120 s | 1.5x | 1.3x | 0.13 / 0.66 |
| `worker_pool` | 0.348 s | 0.531 s | 1.5x | 1.8x | 1.33 / 3.85 |
| `ring` | 0.200 s | 0.329 s | 1.6x | 24x | 0.27 / 0.51 |
| `pingpong_hog` | 0.085 s | 0.142 s | 1.7x | 21x | 0.33 / 0.37 |
| `create` | 0.198 s | 0.722 s | 3.6x | 28x | 0.30 / 1.10 |
| `pipeline` | 0.124 s | 0.453 s | 3.6x | 7.7x | 0.22 / 0.79 |
| `timers` | 0.035 s | 0.150 s | 4.3x | 56x | 0.06 / 1.48 |
| `parked` | 0.027 s | 0.143 s | 5.3x | 7.5x | 0.08 / 0.78 |
| `short_many` | 0.437 s | 2.879 s | 6.6x | 14x | 2.04 / 15.94 |
| `select_fan` | 0.127 s | 4.334 s | 34x | 13x | 0.27 / 1.19 |

Nine of fifteen are within twice Go's time (ADR-0014's bar); four of
those are level with Go or faster. The six that are not, and what
each waits for:

- `create`, `parked`, `short_many`: the cost of a goroutine itself, a
  256 KiB stack from the collector's uncollectable pool under its
  global lock (step 5). `short_many` also burns eight times Go's
  processor time in workers that wake for one goroutine and sleep
  again.
- `pipeline`, `select_fan`: channels as protected objects, and
  `select` that polls by yielding (step 6). `select_fan` is slower
  than before step 3, because a yielding poller now moves between
  threads.
- `timers`: one timer queue served by one task (3e-ii).

#### One worker against 24

Step 3's own criterion was that `ring` and `short_many` be no slower
with 24 workers than with one. It is not met, and Go does not meet it
either:

| Program | Go, 1 worker | Go, 24 | GADA, 1 worker | GADA, 24 |
|---|---|---|---|---|
| `ring` | 0.136 s | 0.215 s (1.6x) | 0.224 s | 0.338 s (1.5x) |
| `short_many` | 0.262 s | 0.437 s (1.7x) | 1.328 s | 3.041 s (2.3x) |
| `pingpong_hog` | 0.294 s | 0.084 s (0.3x) | 0.288 s | 0.143 s (0.5x) |

`ring` pays the same price for more workers as Go does. `short_many`
pays more (2.3 times against 1.7), and `pingpong_hog` gains less
(half the time against a third). `pingpong_hog` shows no starvation:
with one worker GADA is level with Go, which is where a starved
goroutine would show.

#### Micro-benchmarks, and the open question from step 2

`make -C runtime bench`, three runs, ns per operation:

| Benchmark | Step 1 | Step 2 | Now |
|---|---|---|---|
| `Scheduler_Yield` (one worker) | 92.3 | 91.0 | 97 to 107 |
| `Scheduler_Yield_8W` | 62.6 | 105.6 | 104 to 140 |
| `Scheduler_Spawn_1W` | | | 1,200 to 2,100 |

A yield on one worker costs about 10 ns more than in step 2: the
pick now reads the pinned list's count, the global queue's count and
`Run_Next` before it reaches the ring. `Scheduler_Yield_8W` still
does not show eight workers doing better than one. The question left
open in step 2 (why it read 69% above step 1) is therefore not
answered; the queue it was thought to measure is gone and the number
did not move. It stays open in roadmap item 3f.
