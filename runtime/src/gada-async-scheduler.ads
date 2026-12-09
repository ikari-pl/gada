--  Gada.Async.Scheduler — M:N goroutine scheduler over Ada tasks.
--
--  Public API for the runtime that lowers Go's `go func() { ... }()`,
--  channel send/receive, and `select` onto Ada tasks + libco userspace
--  contexts. Per ADR-0004 (M:N goroutine scheduler over Ada tasks +
--  libco for hosted), each goroutine owns a fixed-size libco context;
--  a small pool of `Worker` Ada tasks drains a shared run queue,
--  Switch_To-ing into each goroutine cooperatively.
--
--  Sub-items 3a + 3b + 3c + 3d + 3e ship the multi-worker shape:
--    * pool of Worker tasks sized by System.Multiprocessors.Number_Of_CPUs
--      (overridable via Init (Workers => N)),
--    * shared FIFO run queue for fresh spawns,
--    * worker-local SPSC list for YIELDED self-injection (sub-item 3c),
--    * goroutines are not bound to a worker (ADR-0014, item 1): a
--      parked goroutine resumes on whichever worker pops it, unless it
--      called Pin,
--    * Spawn / Yield / Init / Shutdown / Park / Unpark / Enter_Syscall
--      / Exit_Syscall.
--  Subsequent sub-items extend the body without breaking this spec.
--
--  Usage shape (intentionally minimal — until the compiler's `go`
--  emission lands in item 7, callers wire Spawn directly):
--
--     procedure Hello is
--     begin
--        Ada.Text_IO.Put_Line ("hi from goroutine");
--     end Hello;
--
--     Gada.Async.Scheduler.Init;             --  defaults to Number_Of_CPUs
--     declare
--        G : constant Goroutine_Id :=
--          Gada.Async.Scheduler.Spawn (Hello'Access);
--     begin
--        null;
--     end;
--     Gada.Async.Scheduler.Shutdown;         --  blocks until Hello has run
--
--  Layering: this is the only `Gada.Async` package that is *allowed*
--  to depend on `Gada.Async.Context`. Channels, select, and timers
--  build on Park/Unpark exposed here, not on the raw context API.

with Ada.Exceptions;
with System;
with System.Atomic_Operations.Integer_Arithmetic;

with Gada.Core.Memory.Pools;

package Gada.Async.Scheduler is

   --  Opaque handle to a scheduled goroutine. Returned by Spawn,
   --  consumed by the future Park/Unpark surface (item 3d). Today
   --  callers do not need to do anything with the handle — Shutdown
   --  reaps everything — but exposing it now keeps the spec stable.
   type Goroutine_Id is private;

   No_Goroutine : constant Goroutine_Id;

   --  User-supplied entry procedure for a goroutine. Returns naturally
   --  when the goroutine is "done"; the scheduler reaps it without the
   --  caller doing anything. Cooperative yield happens via Yield
   --  (below) at the body's discretion.
   type Goroutine_Body is access procedure;

   --  Bring up the worker pool. Workers = 0 means
   --  System.Multiprocessors.Number_Of_CPUs. Calling Init twice
   --  without an intervening Shutdown is a precondition violation.
   procedure Init (Workers : Natural := 0);

   --  Schedule Body to run as a new goroutine. Returns a handle
   --  immediately; Body may not have started executing by the time
   --  Spawn returns. Spawn is callable from any context — from inside
   --  a goroutine, from a non-goroutine task, from the main task.
   --  Calling Spawn before Init is a precondition violation.
   function Spawn (Body_Proc : Goroutine_Body) return Goroutine_Id
     with Pre => Body_Proc /= null;

   --  Closure-carrying Spawn. Identical to the no-arg form but stashes
   --  an opaque per-spawn payload pointer the goroutine body can read
   --  back via Closure (Current). The goroutine's record, which holds
   --  Closure until the body reads it, is scanned by the collector; a
   --  payload that holds collected pointers must itself be scanned
   --  memory (the compiler allocates `go f(x, y)` records from
   --  Gada.Core.Memory.Pools.Scanned). Nothing checks this: a payload
   --  from a plain `new` whose collected pointers are held nowhere else
   --  can lose them before the body reads it, so hand-written callers
   --  declare the payload's access type with
   --  `Storage_Pool => Gada.Core.Memory.Pools.Scanned` (or pass memory
   --  from Allocate_Uncollectable). This is the seam the compiler lowers
   --  `go f(x, y)` onto: the generated Allocate_Closure_<n> helper
   --  heap-allocates a record holding x and y *at the spawn site*
   --  (matching Go's "args evaluated at the go statement" rule), passes
   --  its address here, and the generated Go_Worker_<n> reads it back,
   --  unpacks the fields into locals, and calls f. The scheduler treats
   --  Closure as opaque — it never dereferences it. Closure may be
   --  Null_Address (it is, for the no-arg form, which delegates here).
   function Spawn
     (Body_Proc : Goroutine_Body;
      Closure   : System.Address) return Goroutine_Id
     with Pre => Body_Proc /= null;

   --  Return the opaque closure pointer stashed by the Spawn that
   --  created G, or Null_Address if G was spawned via the no-arg form
   --  (or is No_Goroutine). Generated Go_Worker_<n> code calls
   --  Closure (Current) once at entry and unchecked-converts the result
   --  to its per-spawn record-access type. Distinct from Get_Local_
   --  Storage: the closure is set *once at spawn* and read at entry,
   --  whereas local storage is mutated *during* the goroutine's run.
   function Closure (G : Goroutine_Id) return System.Address;

   --  Return a handle to the goroutine currently running on the
   --  caller's OS thread. Returns No_Goroutine outside a goroutine
   --  context (main task before Spawn, non-worker task post-Init,
   --  etc.). Channels and any other rendezvous primitive needs this
   --  so a goroutine that is about to Park can stash its own handle
   --  in the wait slot the unparker will later drive Unpark on.
   function Current return Goroutine_Id;

   --  Cooperative yield. When called from inside a goroutine,
   --  suspends the goroutine and returns control to its worker; the
   --  worker may pick up another goroutine and round-robin back.
   --  Calling Yield from a non-goroutine context is a no-op (so
   --  generated code can call it unconditionally without first
   --  asking "am I in a goroutine?").
   procedure Yield;

   --  Suspend the calling goroutine indefinitely. Unlike Yield, the
   --  goroutine is NOT re-enqueued — it sits in suspended limbo until
   --  somebody calls Unpark on its handle. The worker is free to pick
   --  up other goroutines in the meantime. Calling Park from a non-
   --  goroutine context is a no-op (matches Yield).
   --
   --  This is the primitive Phase 3 channel-receive-on-empty-channel,
   --  select-with-no-ready-case, and timer-wait will be built on. Item
   --  3d ships Park/Unpark; the higher-level uses arrive in items 4-6.
   procedure Park;

   --  Make the goroutine identified by G eligible to run again. It
   --  resumes on whichever worker takes it next, which need not be the
   --  one it parked on. Calling Unpark on No_Goroutine is a documented
   --  no-op.
   --
   --  One Unpark makes one Park return. The two may come in either
   --  order: an Unpark that arrives before the goroutine has parked
   --  (or before it has ever run) is kept, and its next Park returns
   --  at once. A second Unpark before that Park is absorbed, so a
   --  caller must not count on two Unparks releasing two Parks.
   --
   --  Two rules for callers follow:
   --    * Give exactly one Unpark for each wait a goroutine registers,
   --      and have the goroutine Park exactly once for it. An Unpark
   --      nobody parks for stays behind and makes the goroutine's next
   --      Park, for whatever reason, return at once. Channel send and
   --      receive read their wait slot after one Park without
   --      checking again, so they would read a slot nobody filled.
   --      Code that cannot keep the pairing must re-check its
   --      condition in a loop around Park.
   --    * Do not Unpark a goroutine that may have finished: its record
   --      is freed when it ends. Keep an id only for the wait it
   --      belongs to.
   --
   --  Where the goroutine resumes: on the worker it last ran on,
   --  unless wake-ups have found that worker busy, without a visit to
   --  the run queue, for longer than the move threshold (below); then
   --  on whichever worker is free first. Nothing takes work from a
   --  busy worker yet, so the first goroutine woken for a worker in a
   --  long computation waits for it, and so does one queued just
   --  before the computation starts (ADR-0014 step 3).
   --
   --  Unpark is callable from any context: from inside a (different)
   --  goroutine, from a non-worker task, from the main task.
   procedure Unpark (G : Goroutine_Id);

   --  ## Pinning (Go's runtime.LockOSThread)
   --
   --  Pin keeps the calling goroutine on the worker, and so the OS
   --  thread, it is running on: from then on it is woken only there.
   --  Unpin lets it move again. Both are no-ops outside a goroutine.
   --  For code that keeps per-thread state of its own across a Park
   --  (a C library with thread affinity, say).
   procedure Pin;
   procedure Unpin;

   --  ## Tuning and test seams (not part of the Go surface)

   --  How long wake-ups must have seen a worker busy, with no visit
   --  to the run queue, before a goroutine woken for it is given to
   --  another worker instead of waiting for it. The time counts from
   --  the first wake-up that found the worker in that stretch. 0.0 or less moves
   --  whenever the worker is busy at all; 1.0e9 seconds or more never
   --  moves. The default is 10 ms; see the body for why it is not
   --  shorter yet.
   procedure Set_Move_Threshold (After : Duration);

   --  The threshold as stored, in nanoseconds. For tests.
   function Move_Threshold_Nanoseconds return Long_Long_Integer;

   --  When set, every worker calls Hook after a goroutine
   --  that is parking has switched back to it and before the worker
   --  commits the park, which holds open the window in which an
   --  Unpark finds the goroutine neither running nor parked. Null (the
   --  default) for normal running.
   type Parking_Hook is access procedure;
   procedure Set_Parking_Hook (Hook : Parking_Hook);

   --  ## Syscall hand-off API (sub-item 3e)
   --
   --  Enter_Syscall and Exit_Syscall are the runtime-side hooks that
   --  the compiler-emitted I/O wrappers (and any hand-written Ada code
   --  that wants the same shape) call when the calling goroutine is
   --  about to do work that does NOT happen on its worker — most
   --  notably a blocking syscall dispatched to a helper thread.
   --
   --  Today these are Park / Unpark equivalents (a single Park already
   --  yields the worker, so siblings make progress while the caller is
   --  off-CPU; that is exactly the property the syscall-handoff path
   --  needs). The separate symbols exist for two reasons:
   --
   --    (1) Generated I/O wrappers in Phase 4 will be auditable / grep-
   --        pable: every place a Go-source `os.File.Read` or similar
   --        crossed into "this might block" emits Enter_Syscall / Exit
   --        _Syscall, never raw Park / Unpark.
   --
   --    (2) A future helper-thread monitor (stuck-syscall watchdog,
   --        observability counter, sub-item 3e+) can be wired into
   --        Enter / Exit without touching every Park / Unpark caller.
   --
   --  Usage shape: the GOROUTINE calls Enter_Syscall and is parked.
   --  An EXTERNAL task — typically the helper thread that is about to
   --  perform the blocking operation, or the main task in test code —
   --  performs the blocking work, then calls Exit_Syscall (G) on the
   --  goroutine's saved Goroutine_Id. The goroutine resumes from
   --  Enter_Syscall, possibly on another worker's thread (Pin first
   --  if it must stay on one).
   --
   --  Enter_Syscall is *not* a no-op-and-do-the-work primitive. The
   --  body itself does no I/O. Per (2), the caller must arrange for
   --  the actual blocking work to happen on a thread other than the
   --  goroutine's worker; otherwise the worker stalls and there is no
   --  point in the handoff. Phase 4's per-syscall wrappers own that
   --  arrangement.
   procedure Enter_Syscall;
   procedure Exit_Syscall (G : Goroutine_Id);

   --  ## Per-goroutine local storage (Phase 3 panic-promotion seam)
   --
   --  An opaque one-pointer slot hung off each goroutine, plus a
   --  main-task fallback for the non-goroutine context. `Get_Local_
   --  Storage` returns the slot of the goroutine currently running on
   --  the caller's OS thread (`Current`); `Set_Local_Storage` writes
   --  it. Outside any goroutine (the main task before/after Spawn) both
   --  route to a package-body `Main_Local_Storage` global instead.
   --
   --  The slot is deliberately a bare `System.Address`, not a typed
   --  field: `Gada.Core.Panic` — the first consumer — is generic over
   --  its payload type and sits at a layer the scheduler must not know
   --  about. The consumer allocates a typed record, stores its
   --  `'Address` here, and hands `Set_Local_Storage` a `Finalizer` the
   --  scheduler invokes when the goroutine is reaped, so the typed
   --  block is reclaimed without the scheduler ever naming its type.
   --  This generalises beyond panic: any future per-goroutine state
   --  (recover stacks, race-detector shadow data) registers the same
   --  way. v1 has a single slot and a single consumer; multiplexing
   --  several consumers onto one slot is a later concern.
   --
   --  Why not `pragma Thread_Local_Storage`? GADA is M:N — many
   --  goroutines share one worker (one OS thread). TLS partitions by
   --  OS thread, but panic state must partition by *goroutine*: two
   --  goroutines on the same worker would otherwise clobber each
   --  other's panic stack across a Yield. The per-record slot travels
   --  with the cothread automatically, exactly like Body_Proc does.
   type Storage_Finalizer is access procedure (Addr : System.Address);

   function Get_Local_Storage return System.Address;
   procedure Set_Local_Storage
     (Addr      : System.Address;
      Finalizer : Storage_Finalizer := null);

   --  ## Unrecovered panics in goroutines
   --
   --  Go ends the whole program when a panic in any goroutine is not
   --  recovered: the goroutine's deferred calls run, "panic: <v>" goes
   --  to standard error and the process exits with status 2. When a
   --  goroutine body raises, the scheduler therefore calls the
   --  installed Unhandled_Handler with the occurrence, still on that
   --  goroutine (so its per-goroutine panic state is readable), and
   --  never lets the exception reach libco's C entry. With no handler
   --  installed it calls Gada.Core.Process.Unhandled, which reports a
   --  runtime error and exits 2. A generated program that has a
   --  Gada.Core.Panic instance installs that instance's Goroutine_Exit,
   --  which also knows Go panic values and their report chain.
   --
   --  The handler is expected to end the process; if it returns or
   --  raises (an AUnit exit seam does), the goroutine is reaped as if
   --  it had returned.
   type Unhandled_Handler is access procedure
     (E : Ada.Exceptions.Exception_Occurrence);

   procedure Set_Unhandled_Handler (H : Unhandled_Handler);

   --  Block until every spawned goroutine has finished, then tear
   --  down the worker pool. After Shutdown returns, Init must be
   --  called again before any Spawn. Calling Shutdown without a
   --  prior Init is a no-op (idempotent half-init / half-teardown,
   --  matching the Free contract on Gada.Async.Context).
   procedure Shutdown;

   --  Introspection for Gada.Std.Runtime (Go runtime.NumGoroutine /
   --  GOMAXPROCS). Live counts; both are 0 before Init / after
   --  Shutdown.
   function Live_Goroutines return Natural;
   function Live_Workers return Natural;

   --  ## Main-task blocking and deadlock detection
   --
   --  A non-goroutine caller (the main task) cannot Park, so blocking
   --  channel operations wait in Main_Block instead: woken by the other
   --  side, with a poll as the fallback. Go aborts with
   --  "fatal error: all goroutines are asleep - deadlock!" when main
   --  blocks and nothing can ever wake it; GADA reports the same, but
   --  only when it can *prove* it, and only once a generated main has
   --  opted in (hand-written Ada may feed channels from plain tasks
   --  the scheduler cannot see):
   --
   --    * detection is enabled (Set_Deadlock_Detection (True)),
   --    * no goroutine is in flight at all (running, runnable or
   --      parked — a parked one might still be woken, so v1 stays
   --      conservative and never reports while any goroutine lives),
   --    * no external waker is armed (Add_Waker / Remove_Waker — the
   --      time service counts each pending timer),
   --    * and the operation is still not ready on a re-poll after that
   --      observation (a goroutine's last send lands before its reap).
   --
   --  A false report is worse than a hang, so any doubt means "keep
   --  polling".

   Main_Poll_Interval : constant Standard.Duration := 0.001;

   procedure Set_Deadlock_Detection (On : Boolean);

   --  External progress sources (e.g. one per pending timer). Remove
   --  only after the wake-up it stands for has been delivered.
   procedure Add_Waker;
   procedure Remove_Waker;
   function Pending_Wakers return Natural;

   --  True when detection is on and neither goroutines nor wakers
   --  exist (one atomic snapshot).
   function No_Progress_Possible return Boolean;

   --  Go's deadlock crash: print the fatal line to standard error and
   --  end the process with status 2 (Gada.Core.Process.Finish).
   procedure Report_Deadlock;

   --  What a non-goroutine task waits on, one per channel. Notify after
   --  any operation that may let a blocked one on the same object
   --  proceed; it costs one atomic read when nobody waits.
   type Main_Waiter is limited private;
   procedure Notify (W : in out Main_Waiter);

   --  Main-task wait loop shared by every blocking channel operation:
   --  calls Try until it returns True (the operation completed — got a
   --  value, stored one, or observed close), and calls Report_Deadlock
   --  when progress is provably impossible (see above). Between attempts
   --  it spins briefly, then sleeps until Notify (W) or, as the fallback
   --  the deadlock check needs, for Main_Poll_Interval.
   generic
      with function Try return Boolean;
   procedure Main_Block (W : in out Main_Waiter);

   --  Go's `select {}`: block forever. A goroutine parks and is never
   --  woken; main waits in Main_Block on an operation that never
   --  completes, so once nothing else can make progress it ends in
   --  Go's deadlock report, and while other goroutines run they do.
   procedure Block_Forever;

   --  True between Init and Shutdown.
   function Is_Running return Boolean;

   --  Worker count a later Init (Workers => 0) uses instead of
   --  Number_Of_CPUs (Go runtime.GOMAXPROCS recorded while the pool
   --  cannot be resized). 0 restores the default.
   procedure Set_Default_Workers (N : Natural);
   --  The count Init (Workers => 0) would start right now: the count
   --  given to Set_Default_Workers, else the GOMAXPROCS environment
   --  variable when it holds a positive number (capped at 256, as Go
   --  reads it at start-up), else Number_Of_CPUs.
   function Default_Workers return Positive;

private

   type Waiter_Count is new Integer with Atomic;
   package Waiter_Ops is
     new System.Atomic_Operations.Integer_Arithmetic (Waiter_Count);

   --  Opened stays set until a sleeper takes it, so a Notify that comes
   --  just before the sleep is not lost.
   protected type Gate is
      procedure Open;
      entry Wait;
   private
      Opened : Boolean := False;
   end Gate;

   type Main_Waiter is limited record
      Waiting : aliased Waiter_Count := 0;
      G       : Gate;
   end record;

   --  A Goroutine_Id is a thin wrapper around the heap-allocated
   --  Goroutine_Record (defined in the body). The wrapper exists so
   --  we can stash an Id in a hashed map keyed on something other
   --  than its address later (item 3d's Unpark needs to find a
   --  goroutine by handle without traversing the run queue).
   --
   --  Goroutine records live in the collector's uncollectable pool:
   --  scanned like collected memory, freed explicitly at reap. A record
   --  holds the spawn payload pointer (and, with escaping closures, the
   --  closure object) from Spawn until the goroutine runs; on the Ada
   --  heap that pointer would be invisible to the collector, and what
   --  it points at could be collected before the goroutine starts.
   type Goroutine_Record;
   type Goroutine_Access is access all Goroutine_Record
     with Storage_Pool => Gada.Core.Memory.Pools.Scanned;
   --  The body converts this type to and from System.Address to keep
   --  the running goroutine in Gada.Async.Thread_Local.
   pragma No_Strict_Aliasing (Goroutine_Access);

   type Goroutine_Id is record
      Ref : Goroutine_Access := null;
   end record;

   No_Goroutine : constant Goroutine_Id := (Ref => null);

end Gada.Async.Scheduler;
