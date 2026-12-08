---
type: adr
title: "ADR-0014: Scheduler v2 — goroutines move between workers, per-worker queues, main as a goroutine"
status: proposed
created: 2026-12-08
deciders: [gada-core]
tags: [runtime, scheduler, concurrency, goroutines, channels, performance]
related:
  - "[[0004-scheduler-libco-for-v1]]"
  - "[[0006-runtime-performance-bar]]"
  - "[[0007-libco-vendoring]]"
  - "[[0013-closure-representation]]"
  - "[[roadmap/09-language-completeness]]"
---

# ADR-0014: Scheduler v2 — goroutines move between workers, per-worker queues, main as a goroutine

## Context

The hosted scheduler built under [[0004-scheduler-libco-for-v1]] gets
slower when it is given more worker threads. Medians of five runs of
`benchmarks/goroutines` on an M2 Ultra (24 CPUs, loaded), runtime and
program at `-O2`, measured 2026-12-08:

| Program | Go, 24 threads | GADA, 1 worker | GADA, 24 workers |
|---|---:|---:|---:|
| `ring` | 0.14 s | 0.58 s | 7.7 s |
| `short_many` | 0.31 s | 1.21 s | 4.7 s |
| `worker_pool` | 0.27 s | 0.54 s | 0.64 s |
| `cpu_baseline` (no goroutines) | 0.79 s | n/a | 0.43 s |

With one worker GADA is 2 to 4 times slower than Go. With 24 it is 2
to 50 times slower. Go limited to one thread stays at 0.25 to 0.31 s.
Memory for 10,000 blocked goroutines is 578 MiB against Go's 33 MiB.

The causes are in the design, not in tuning:

1. **A goroutine is bound to the worker that first ran it**
   (`Bound_Worker`). A goroutine that wakes a partner bound to another
   worker makes that worker's thread wake through the kernel, once per
   message. Go runs the woken goroutine next on the waker's thread.
2. **One protected object, `Run_Queue`, holds the shared queue, every
   worker's inbox and the idle workers.** Every spawn, every wake-up
   and every idle worker takes its lock, and GNAT re-evaluates entry
   barriers on each exit.
3. **Channels and `sync` are protected objects** and allocate a wait
   record on the heap for each blocked operation.
4. **A spawn takes the collector's allocator lock about five times**
   (record, stack, their frees) and allocates a fresh 256 KiB stack.
5. **Main is not a goroutine.** It blocks through `Main_Block`, a
   separate wait path with a 1 ms poll as fallback, and `select` on
   main polls.
6. **No preemption check is emitted.** ADR-0004 called for
   `Maybe_Yield` at function entry; the compiler never emitted it.
7. **The runtime and generated programs are built at `-O0`.**

The binding in (1) rests on a claim in the sources ("a cothread cannot
be resumed on another OS thread", attributed to ADR-0007 section 4).
That claim is not true of the build we ship. ADR-0007 section 4 is the
platform matrix and says nothing about threads, and since the
`-DLIBCO_MP` fix libco's only per-thread state is the active-handle
pointer. `Context_Suite`'s "a context parked on one thread resumes on
another" test moves one context between two tasks on every hop, parked
inside an exception handler, while a third task collects: 200,000
moves and about 39,000 collections in the spike, no failure. One real
hazard turned up: GNAT counts abort deferral per task, and a context
that moves inside a controlled `Finalize` (where deferred Go calls
run) leaves the count at 1 on one task. With
`No_Abort_Statements` and `Max_Asynchronous_Select_Nesting => 0` the
compiler emits no deferral calls and the count stays 0.

The owner's direction (2026-12-08) is that spawn cost, scaling across
workers and memory per goroutine are goals, measured against Go, and
that the scheduler should beat Go where it can. CLAUDE.md's non-goal
(no promise of parity with `gc` overall) stands; this ADR narrows the
scheduler exception of [[0006-runtime-performance-bar]].

## Decision

This applies to the hosted profile only. The Ravenscar profile of
ADR-0004 (one task per goroutine, channels as protected objects with
ceiling locking) is unchanged.

1. **Goroutines are not bound to a worker.** Any worker may resume
   any runnable goroutine. Four rules make that safe:
   - *Commit after the switch.* A goroutine that parks becomes
     resumable only after its worker has switched off its stack.
     `State` is atomic and changes by compare-and-swap:
     `RUNNING → PARKING` on the goroutine, `PARKING → PARKED` on the
     worker's own stack. An `Unpark` that finds `PARKING` swaps it to
     `READY` and does not enqueue; the worker, whose swap then fails,
     enqueues it. No two threads are ever on one stack.
   - *Exit to the current worker.* A finished goroutine switches to
     the context of the worker it is on, read at that moment. The
     "first context that entered" recorded in the stack header is no
     longer used for goroutines.
   - *No thread-local value is carried across a switch.* Runtime code
     reads `Current_Goroutine`, the worker record and the C
     `gada_thread_state` again after every switch, through accessors
     that are not inlined into the frame that switched. Generated
     code holds no thread-local addresses.
   - *No abort.* The runtime and generated programs are compiled
     with `pragma Restrictions (No_Abort_Statements)` and
     `(Max_Asynchronous_Select_Nesting => 0)`. Each switch already
     installs the goroutine's secondary stack on the current task
     (ADR-0013).

2. **Each worker owns a run queue.** A fixed ring of 256 goroutines:
   the owner pushes and pops without a lock, other workers steal half
   with compare-and-swap. One global queue under a short lock takes
   overflow and goroutines made runnable by tasks that are not
   workers. `Run_Queue`'s protected object keeps only `Init` and
   `Shutdown`. The queue code lives in one package whose spec states
   the sequential contract; its body is `SPARK_Mode => Off`.

3. **A woken or spawned goroutine runs on the thread that woke or
   spawned it.** Each worker has a `Run_Next` slot. `Unpark` and
   `Spawn` from a goroutine put the target there; the displaced
   occupant goes to the tail of the worker's queue. After 61
   consecutive picks from `Run_Next` and the local queue, a worker
   takes one goroutine from the global queue first, so nothing waits
   forever.

4. **Idle workers sleep on their own semaphore, and at most one
   worker searches at a time.** A worker with nothing to run steals,
   then registers as idle and sleeps. Making a goroutine runnable
   wakes one idle worker only when no worker is already searching.
   There is no shared entry that every idle worker waits on.

5. **Main is a goroutine.** A generated program starts the scheduler
   and runs `main.main` as the first goroutine on a stack of the
   size the main thread has today (8 MiB, committed lazily). The
   process ends when it returns ([[0011-go-main-return-exit]]).
   Deadlock is reported when every worker is idle and no waker is
   armed, which also covers the case where goroutines exist but all
   are parked.

6. **Channels, `select` and `sync` use no protected objects and
   allocate nothing to block.** Each object has a small spin lock
   that is never held across a switch. The wait record is a field of
   the blocked operation's frame, linked into the object's list; the
   collector already scans parked stacks. A task that is not a
   goroutine (hand-written Ada) blocks through the same record with
   a suspension object as its wake-up, which replaces `Main_Block`
   and its poll.

7. **Dead goroutines are reused.** Each worker keeps up to 64 dead
   goroutines (record, stack and secondary stack together) and takes
   one on spawn without the collector's lock. Surplus goes to a
   global list that a collection trims. A cached stack stays
   registered with the collector and is marked empty.

8. **Preemption is a cooperative check on a global flag.** The
   compiler emits a load and branch of one atomic Boolean at loop
   back-edges and function entry. A monitor task sets it when a
   goroutine has run for 10 ms while others wait; the slow path
   yields only the goroutine that is over its time. This replaces
   ADR-0004's unbuilt `Maybe_Yield`.

9. **`-O2` is the default for the runtime and for generated
   programs.** `-O0` remains for the coverage build.

10. **The bar.** On every program in `benchmarks/goroutines`, with
    workers equal to `GOMAXPROCS`, on Linux and macOS: GADA takes at
    most twice Go's time, and no program is slower with N workers
    than with one. The 5× scheduler exception in ADR-0006 is
    withdrawn when step 6 below lands. Beating Go on yield, on
    same-thread hand-off and on compute is a target that is reported,
    not a gate.

11. **Specialisation passes follow the general scheduler.** Where
    the transpiler proves a narrower case over the whole program, it
    emits a narrower form than Go's runtime, which must serve every
    case. Each pass has a conservative proof, falls back to the
    general form when the proof fails, and is switched off for any
    item exported to Ada callers or reached by reflection or
    `unsafe`, since those can supply values the transpiler never
    saw. A pass ships with a conformance case for the specialised
    form and one for the fallback, and with a benchmark against Go.
    The candidates, in order:
    - *Direct interface calls.* A call through an interface with one
      possible concrete type becomes a direct call.
    - *Producer and `range`.* A goroutine that only feeds an
      unbuffered channel read by one `range` loop becomes a direct
      switch between the two, without the scheduler.
    - *One sender, one receiver.* A channel proven to have one of
      each, and never used in `select`, becomes a lock-free ring.
    - *Sized stacks.* A goroutine whose call graph is bounded and
      not recursive is spawned with the stack size GCC reports
      (`-fcallgraph-info=su`) instead of the default.
    - *Proved checks.* In `-mode=spark`, a check that `gnatprove`
      discharges is compiled out.
    - *Confined locks.* A `sync.Mutex` guarding data that never
      leaves one goroutine is removed.

    No pass starts before step 5: until then the general costs are
    2 to 50 times Go's and hide what a pass gains.

### Order of work

Each step is one PR with benchmark numbers against Go in
`runtime/PERF.md`.

| Step | Content | Done when |
|---|---|---|
| 0 | Benchmarks: add `select`, mutex contention, timers, a pipeline, a spawn storm and Go's ping-pong; report spread; a Linux run on a quiet machine | `tools/bench_goroutines.py` prints all of them on both systems |
| 1 | `-O2` (item 9) and the abort restrictions | `make test`, `make conformance`, `make coverage-gate` pass at `-O2` |
| 2 | Movable goroutines (item 1) with the existing queue | scheduler suites pass with binding removed; a stress test resumes every goroutine on a worker other than its last |
| 3 | Per-worker queues, `Run_Next`, idle workers (items 2 to 4) | `ring` and `short_many` are no slower with 24 workers than with 1 |
| 4 | Main as a goroutine (item 5) | conformance unchanged; `Main_Block` unused by generated code |
| 5 | Channels, `select`, `sync` (item 6) | no allocation per blocked operation; channel suites pass |
| 6 | Goroutine reuse (item 7) | spawn at most twice Go's cost; item 10 holds |
| 7 | Preemption check (item 8) | a goroutine in `for {}` does not stop others from running |
| 8+ | Specialisation passes (item 11), one PR each | the pass's two conformance cases pass, and its benchmark beats the general form |

## Consequences

- **What now becomes easier.** A wake-up no longer crosses threads,
  so adding workers stops costing time. Main needs no wait path of
  its own, `select` on main stops polling, and deadlock detection
  becomes exact. Blocking allocates nothing. Hand-written Ada tasks
  wait on channels without a poll. The specialisation passes are
  where GADA can be faster than Go and not only as fast: Go compiles
  package by package against one general runtime, and has no prover.
- **What now becomes harder.** The hot paths are lock-free code that
  the Ada type system and SPARK do not check; they need stress tests
  under the race detector and on Linux, and bugs in them are rare
  and hard to reproduce. Every runtime function that spans a switch
  must follow the thread-local rule, at `-O2` where the compiler
  caches such addresses. User Ada code linked into a GADA program
  can no longer use `abort` or asynchronous `select`. Main's stack
  becomes a goroutine stack, so deep recursion in main depends on
  the 8 MiB reservation until stacks can grow. Coverage of the
  runtime at 100% gets harder for paths that only a race reaches.
  Every specialisation pass adds a second form of the same Go
  construct to keep correct, and a wrong proof is silent corruption,
  so each proof must refuse when in doubt.
- **What is now off-limits.** Binding a goroutine to a worker, or
  any code that assumes a goroutine resumes on the thread it parked
  on. Protected objects, entries or heap allocation on the spawn,
  yield, park, wake or channel paths of the hosted profile. A
  separate blocking path for main in generated code. Growing stacks,
  a network poller and handing a worker's queue away during a
  blocking call are not decided here; each needs its own ADR, and
  memory per goroutine stays above Go's until the first exists.

## Alternatives considered

**Keep the binding and tune the queue.** Per-worker sleep slots,
spinning before `Pop`, a smaller entry family and one global main
waiter were all tried in December 2026. None changed `ring`, because
the cost is the kernel wake-up between two bound goroutines, which no
queue change removes.

**Default to one worker.** Today one worker beats 24 on every
goroutine benchmark. Rejected: it gives up parallel execution, which
is the reason to multiplex goroutines over threads at all.

**Per-worker protected objects.** Keeps the code in checked Ada. A
protected call still locks a mutex and re-evaluates barriers, and an
entry call that blocks still sleeps in the kernel. Kept for `Init`
and `Shutdown` only.

**Replace libco.** The switch itself costs tens of nanoseconds and
is not on the list of causes. Moving goroutines needed no change to
libco.

**Stack reuse alone.** Tried and measured: no gain while the queue
lock dominates. It is step 6, after the queues, and is re-measured
there.

**Go's design in full** (growing stacks, precise collection,
signal-based preemption). Closed by ADR-0003 and ADR-0004; this ADR
takes the scheduling structure and leaves those.

## See also

- [[0004-scheduler-libco-for-v1]] — this ADR replaces its hosted
  queueing and its `Maybe_Yield`; its Ravenscar profile stands.
- [[0006-runtime-performance-bar]] — item 10 narrows its scheduler
  exception.
- [[0013-closure-representation]], "Collector roots" — the switch
  protocol that already works per thread, not per goroutine.
- `runtime/tests/context_suite.adb`,
  `Test_Context_Moves_Between_Threads` — the premise of item 1.
- `runtime/PERF.md` — the measurements.
