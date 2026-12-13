---
type: adr
title: "ADR-0014: Scheduler v2 — goroutines move between workers, per-worker queues, main as a goroutine"
status: accepted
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

1. **Goroutines are not bound to a worker by default.** Any worker
   may resume any runnable goroutine. A goroutine can be pinned to
   its thread (Go's `runtime.LockOSThread`, and calls into code that
   needs one thread); a pinned goroutine is never stolen. These rules
   make movement safe:
   - *Commit after the switch.* A goroutine that parks becomes
     resumable only after its worker has switched off its stack.
     `State` is atomic and changes by compare-and-swap:
     `RUNNING → PARKING` on the goroutine, `PARKING → PARKED` on the
     worker's own stack. An `Unpark` that finds `PARKING` swaps it to
     `READY` and does not enqueue; the worker, whose swap then fails,
     resumes it directly. No two threads are ever on one stack.
   - *One claim per park.* A goroutine that waits on several things
     at once (`select`, a timeout) has one claim word carrying a
     generation number. A waker must win a compare-and-swap on it
     before it delivers or unparks; the losers do nothing. Every
     wait record is unlinked before the frame that holds it returns.
   - *Exit to the current worker.* A finished goroutine switches to
     the context of the worker it is on, read at that moment.
   - *Thread-local state is read through a barrier.* GCC keeps the
     address of a thread-local variable across a call, and removes
     a second call to an accessor marked `No_Inline` (GNAT 15.1.2,
     `-O2`, tested 2026-12-08); it has no switch to stop this. Every
     read of `Current_Goroutine`, the processor record and the C
     `gada_thread_state` goes through one accessor that passes the
     address through an empty volatile machine-code statement
     (`System.Machine_Code.Asm`, the pattern of QEMU's
     `coroutine-tls.h`). A build check fails on any other
     thread-local access in the runtime. Generated code holds no
     thread-local addresses.
   - *No abort.* `pragma Restrictions (No_Abort_Statements)` and
     `(Max_Asynchronous_Select_Nesting => 0)` go in the
     configuration file of the whole program, because GNAT's runtime
     drops its own deferral only when no unit violates them.
   - *Nothing per-task is held across a park.* A goroutine does not
     park inside a protected action or while holding the global
     task lock. Task attributes and `Current_Task` name the worker
     and are not used for goroutine state. GNAT's per-task "current
     exception" record is read by `Reraise` and related routines and
     may be stale after a park inside a handler, with or without
     movement; step 1 tests this and fixes what it finds.

   *As built (steps 1 and 2, 2026-12-08).* The park state is a word
   of its own beside `State`, with four values: empty, parking,
   parked, notified. An `Unpark` that finds the goroutine not yet
   parked sets it to notified and queues nothing; the goroutine's
   next `Park` returns at once, or its worker, finding notified where
   it expected parking, queues it. So an `Unpark` may also come before
   the goroutine has run at all. The thread-move test parks inside a
   handler, has the thread handle another exception meanwhile, and
   re-raises after the move; it found nothing to fix. The C
   `gada_thread_state` is read only before the switch and needs no
   accessor; `tools/check_restrictions.sh` fails if a
   `Thread_Local_Storage` variable appears anywhere else in the
   runtime. Moving turned out to cost more than this ADR assumed while
   channels are protected objects: with every wake-up free to move,
   `worker_pool` took ten times as long. Until steps 3 and 6 a woken
   goroutine leaves its last worker only after wake-ups have seen that
   worker busy, with no visit to the run queue, for 10 ms
   (`runtime/PERF.md`, step 2). The worker records nothing when it
   switches: stamping a clock there made a yield measurably slower. A
   worker takes from the shared queue ahead of its own inbox on every
   eighth take, so that a goroutine waiting there cannot starve; item
   3's 61-pick check replaces this.

2. **Scheduling state lives in processor records that a thread
   holds.** A processor owns a run queue, the `Run_Next` slot, the
   goroutine cache (item 7) and a timer heap. There are as many
   processors as `GOMAXPROCS`; a worker thread holds one while it
   runs goroutines. Handing a processor to another thread during a
   blocking call is then an addition, not a redesign. The run queue
   is a fixed ring of 256: the owner pushes and pops without a lock,
   other workers steal half with compare-and-swap, and no hot path
   reads another processor's queue indices. One global queue under
   a short lock takes overflow and goroutines made runnable by tasks
   that are not workers. Atomics use GCC's `__atomic` intrinsics with
   explicit orderings, imported in one package (Ada's
   `System.Atomic_Operations` is sequentially consistent only). The
   ring, and the park and idle protocols of items 1 and 4, are
   checked with GenMC under its weak memory models before they
   merge; stress tests alone are not accepted. GNAT-LLVM compiles
   the Ada to the bitcode GenMC reads (spike of 2026-12-08,
   `tools/modelcheck/spike`: the correct ring passes, and a seeded
   bug that only weak memory exposes is reported). Code to be
   checked therefore lives in packages that call nothing in the Ada
   runtime, take no scalar `out` parameters, and reach threads and
   assertions through a platform package. A pass covers the
   algorithm and the orderings in the source; the shipped code is
   compiled by GCC, not GNAT-LLVM. The protected
   `Run_Queue` keeps only `Init` and `Shutdown`.

3. **A woken or spawned goroutine runs next on the thread that woke
   or spawned it, within limits.** `Unpark` and `Spawn` from a
   goroutine put the target in `Run_Next`; the displaced occupant
   goes to the tail of the ring.
   - The occupant shares the time slice of the goroutine that put
     it there.
   - After 3 consecutive picks from `Run_Next` the processor takes
     from the head of its ring, so two goroutines handing off to
     each other cannot starve it. (Go has no such bound and has an
     open starvation report, issue 73964.)
   - After 61 picks in a row from `Run_Next` and the ring, it takes
     one goroutine from the global queue.
   - A thief takes `Run_Next` only when it found nothing else and
     the occupant has waited longer than a threshold.
   - Filling `Run_Next` does not wake an idle worker; a push to the
     ring may (item 4).
   The two numbers and the threshold are starting values, tuned in
   step 3 against Go's `PingPongHog`.

4. **Idle workers sleep one by one, and wake-ups are chained.**
   - A worker with nothing to run becomes a *searcher* and steals,
     unless searchers already number half the busy processors.
   - Whoever makes a goroutine runnable enqueues it first and then,
     if no worker is searching and a processor is idle, wakes one
     worker as a searcher.
   - A searcher that finds work stops searching and, if it was the
     last searcher, wakes another before it runs the work.
   - A searcher that finds nothing stops searching, then checks
     every ring, the global queue and the timers once more, and
     only then sleeps.
   - A worker sleeps with a deadline: the earliest timer on its
     processor. One sleeping worker may later wait in a network
     poller instead; that slot is reserved here and not built.
   Each worker sleeps on its own futex-style word
   (`os_sync_wait_on_address` on macOS 14.4 and later), not on a
   shared entry.

   *As built (step 3, 2026-12-13).* Items 2 to 4 are in, with these
   differences from the text above:
   - *Filling `Run_Next` does wake an idle worker* when none is
     searching (item 3 said it would not; accepted by the owner,
     2026-12-13). Otherwise nothing is awake
     to take a goroutine left in `Run_Next` behind a worker that goes
     on computing. The disturbance to hand-offs that the rule feared
     is prevented on the thief's side instead.
   - *The thief's threshold is not a time.* A thief takes `Run_Next`
     only from a processor whose pick count did not change across a
     `sched_yield`. The same occupant twice proves nothing (it can be
     the same goroutine on a new turn); an unchanged count does.
   - *The occupant does not share a time slice* yet; there are no
     time slices until step 7.
   - *Workers and processors are still one to one.* The records are
     separate; handing a processor over during a blocking call is not
     built.
   - *Timers are not on processors.* `time.Sleep` parks the goroutine
     on the existing timer queue, served by one task, and a worker
     sleeps without a deadline (roadmap item 3e-ii).
   - *The model check of the idle protocol has one worker.* GenMC
     does not finish with two, so the searcher count and the chain of
     wake-ups rest on unit and stress tests. The ring, the park word
     and the lock are checked as planned; the code is compiled at
     `-O0` for the checker, since GenMC cannot read what GNAT-LLVM
     emits at `-O1` on amd64.
   - *A barrier on both sides of the idle protocol* was not in the
     plan and is required: a release store to a ring followed by a
     load of the idle count is not ordered on x86 or under RC11.
     GenMC shows the lost wake-up when either barrier is removed.

5. **Main is a goroutine.** A generated program starts the scheduler
   and runs `main.main` as the first goroutine on a stack of the
   size the main thread has today (8 MiB, committed lazily). The
   process ends when it returns ([[0011-go-main-return-exit]]).
   Deadlock is reported when every processor is idle and nothing is
   armed: no timer, no goroutine in a blocking call, no poller wait
   and no external waker. That also covers goroutines that exist
   but are all parked.

6. **Channels, `select` and `sync` use no protected objects and
   allocate nothing to block.** The wait record is a field of the
   blocked operation's frame, linked into the object's list; the
   collector already scans parked stacks. Each object has a lock
   that lets one thread spin and makes the rest sleep (the shape Go
   adopted in 1.24 after its spinning lock collapsed under
   contention), never held across a switch. A task that is not a
   goroutine (hand-written Ada) blocks through the same record with
   a sleep word as its wake-up, which replaces `Main_Block` and its
   poll.

7. **Dead goroutines are reused, and stacks are laid out to touch
   one page.** Each processor keeps up to 64 dead goroutines
   (record, stack and secondary stack together), refilled and
   drained in batches, because the collector's uncollectable
   allocation always takes its global lock. Stacks come from
   `mmap` with a guard page below, and the header and secondary
   stack sit at the hot end so a parked goroutine touches one page.
   A cached stack stays registered with the collector and is marked
   empty. An overflow raises `Storage_Error` instead of corrupting
   the neighbouring block, which closes the imperfection "Goroutine
   stacks are a fixed 256 KiB with no guard page".

8. **Preemption is a cooperative check on a global flag, kept out of
   hot loops.** A monitor task sets one atomic Boolean when a
   processor's time slice has run 10 ms while others wait; it times
   the slice, not the goroutine, so a chain through `Run_Next` is
   caught. The compiler emits a load and branch at function entry
   and at loop back-edges, except in leaf functions and in loops
   that already call a function with a check. Counted and `range`
   loops are split so the inner loop has no check. Go measured an
   unelided back-edge check at 5% to 10% on average and gave it up;
   the cost here is reported on `cpu_baseline` in step 7. Signals
   are not used: a goroutine cannot be switched while it is inside
   the allocator lock, the GNAT runtime or C code.

9. **`-O2` is the default for the runtime and for generated
   programs.** `-O0` remains for the coverage build.

10. **The bar.** Measured with at least 10 runs a side and
    `benchstat`, on Linux and macOS, with workers equal to
    `GOMAXPROCS`:
    - on every program in `benchmarks/goroutines` and on Go's own
      runtime benchmark shapes (`CreateGoroutines`, `ChanSync`,
      `ChanProdCons`, `ChanContended`, `PingPongHog`), GADA takes at
      most twice Go's time;
    - no program loses more from N workers, against one, than Go
      does on the same machine (restated 2026-12-13: Go itself is
      slower with 24 workers than with one on `ring` and
      `short_many`);
    - memory per parked goroutine is reported against the floor of
      one page: 4 to 8 KiB on Linux amd64, 16 KiB on Apple arm64
      (about 160 MiB for 10,000 goroutines, where Go uses 33 MiB).
      Matching Go on memory is not reachable on Apple arm64 with
      fixed stacks and is not part of the bar.
    The 5× scheduler exception in ADR-0006 is withdrawn when step 6
    lands. macOS numbers are indicative: Apple silicon has no thread
    affinity and mixes core types. Beating Go is a target that is
    reported, not a gate.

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

    No pass starts before step 6: until then the general costs are
    2 to 50 times Go's and hide what a pass gains.

### Order of work

Each step is one PR with benchmark numbers against Go in
`runtime/PERF.md`.

| Step | Content | Done when |
|---|---|---|
| 0 | Benchmarks: Go's runtime benchmark shapes as transpilable programs, plus `select`, mutex contention, timers and a pipeline; Go's benchmark text format from both sides; wall and CPU time, peak memory; a wake-up latency histogram; a quiet Linux machine; a page map of one parked goroutine | every benchmark prints on both systems with intervals; today's memory per goroutine is explained |
| 1 | `-O2`, the abort restrictions program-wide, the thread-local barrier and its build check, the test of parking inside a handler | `make test`, `make conformance`, `make coverage-gate` pass at `-O2`; the binder rejects a unit that violates the restrictions |
| 2 | Movable goroutines on the existing queue (item 1), with the pin flag and a test hook that holds the `PARKING` window open | the stress test passes at `-O2` on Linux amd64 and arm64 and on macOS |
| 3 | Processor records, rings, `Run_Next` with its limits, the idle protocol, sleep with a deadline, per-processor timers (items 2 to 4) | `ring` and `short_many` lose no more from 24 workers, against one, than Go does; `PingPongHog` shows no starvation |
| 4 | Main as a goroutine (item 5) | conformance unchanged; `Main_Block` unused by generated code |
| 5 | Stacks and goroutine reuse (item 7) | spawn at most twice Go's `CreateGoroutines`; an overflow raises `Storage_Error` on every target; memory per parked goroutine reported |
| 6 | Channels, `select`, `sync` (item 6) | no allocation per blocked operation; item 10 holds |
| 7 | Preemption check (item 8) | a goroutine in `for {}` does not stop others; the cost on `cpu_baseline` is reported |
| 8 | Experiments to beat Go, one PR each, kept only on a significant win: a direct switch from sender to receiver that skips the worker's stack, no context save for a finishing goroutine, a short spin before sleeping, idle workers found without a lock, a lock-free fast path for buffered channels | each reported as a target |
| 9+ | Specialisation passes (item 11), one PR each | the pass's two conformance cases pass, and its benchmark beats the general form |

## Consequences

- **What now becomes easier.** A wake-up no longer crosses threads,
  so adding workers stops costing time. Main needs no wait path of
  its own, `select` on main stops polling, and deadlock detection
  becomes exact. Blocking allocates nothing. Hand-written Ada tasks
  wait on channels without a poll. The specialisation passes are
  where GADA can be faster than Go and not only as fast: Go compiles
  package by package against one general runtime, and has no prover.
- **What now becomes harder.** The hot paths are lock-free code that
  the Ada type system and SPARK do not check; they need model
  checking, stress tests and runs on Linux, and bugs in them are rare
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
- **What is now off-limits.** Binding a goroutine to a worker by
  default, or any code that assumes an unpinned goroutine resumes on
  the thread it parked on. A thread-local read in the runtime that
  bypasses the barrier accessor. Protected objects, entries or heap allocation on the spawn,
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

**A model checker written in Ada**, in the style of Tokio's Loom,
running model threads on our own coroutines. Not needed while GenMC
reads GNAT-LLVM's bitcode, and less complete than GenMC. It becomes
the fallback if that route stops working, since it depends on two
tools agreeing on an LLVM version (21 today) and on a GNAT-LLVM
commit pinned by hand.

**Replace libco.** The switch itself costs tens of nanoseconds and
is not on the list of causes. Moving goroutines needed no change to
libco.

**Stack reuse alone.** Tried and measured: no gain while the queue
lock dominates. It is step 5, after the queues, and is re-measured
there.

**Kotlin's lock-free channel algorithm.** Up to 9.8 times faster
than JVM baselines on 128 threads, but it allocates segments and
keeps waiters in heap cells, which costs most under a conservative
collector and breaks "allocate nothing to block".

**Copying parked stacks out** (libaco reaches about 280 bytes per
parked coroutine). It forbids pointers into a parked frame, which is
where item 6 keeps its wait records. **Split stacks** are x86 Linux
only in GCC. **The collector's incremental mode** rescans every
stack on each cycle regardless.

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
- `reports/GADA scheduler v2 improvements.md` — the research review
  of the first draft of this ADR (2026-12-08), with sources.
