--  Gada.Async.Scheduler body — M:N over a fixed pool of Ada tasks.
--
--  Sub-items 3a + 3b + 3c + 3d of Phase 3. Ships:
--    * pool of Worker Ada tasks sized by System.Multiprocessors.Number_Of_CPUs
--      (overridable via Init (Workers => N)),
--    * shared FIFO run queue for fresh spawns,
--    * worker-local SPSC intrusive list for YIELDED self-injection
--      (sub-item 3c — same thread is both producer and consumer, so no
--      protected lock and no allocation per yield),
--    * a woken goroutine may resume on any worker (ADR-0014, item
--      1): it goes to the Inbox of the worker it last ran on, or to
--      the shared queue when that worker is busy computing; a pinned
--      goroutine always goes to its own worker's Inbox,
--    * Spawn / Yield / Init / Shutdown / Park / Unpark.
--
--  Subsequent sub-items extend this body without breaking the public
--  spec: (e) adds the syscall-handoff API.
--
--  ## State-machine contract (the load-bearing invariant)
--
--  A goroutine yields control to its worker via cooperative Switch_To.
--  libco's co_switch is opaque — there is no in-band signal that says
--  "I yielded vs I'm done vs I parked". So both sides write to the
--  goroutine's State enum *before* switching, and the worker reads it
--  *after* Switch_To returns:
--
--    READY    — Spawn'd or just-Unpark'd, in queue, waiting to run
--    RUNNING  — worker switched in, currently on the libco stack
--    YIELDED  — Yield wrote this then Switch_To'd back to the worker;
--               worker appends it to its Local list
--    PARKED   — Park wrote this then Switch_To'd back; the worker
--               commits the park (see "Parking" below) and leaves G
--               off every queue until an Unpark queues it
--    DONE     — Trampoline-tail wrote this when the body returned
--               naturally (see Gada.Async.Context's tail-stub from
--               sub-item 2f); next worker step reaps the goroutine.
--
--  Without the State write the worker would have no way to tell
--  yielded-resume from finished-reap from parked-suspend.
--
--  ## Goroutines move between workers (ADR-0014, item 1)
--
--  A goroutine is not tied to the worker that first ran it. A parked
--  goroutine that is woken prefers the worker it last ran on, and
--  goes to the shared queue, for any worker, when that one is busy
--  computing (Run_Queue.Inject_Ready). libco's saved context does not
--  care which thread restores it (context_suite's thread-move test).
--  What this asks of the code:
--
--    * A goroutine is queued only once its context is whole: see
--      "Parking" at Goroutine_Record.
--    * Thread-local state is read through Gada.Async.Thread_Local,
--      and never kept across a Park.
--    * A goroutine that ends switches to the worker that last ran
--      it, not to the one that first did (Gada.Core.Memory.Stacks).
--    * No abort deferral is in flight when a goroutine parks
--      (runtime/gnat.adc).
--
--  Not moved: a goroutine that Yields stays on its worker's Local
--  list, and a goroutine that called Pin is woken only on the worker
--  it pinned itself to. Workers do not take work from each other yet.
--
--  The earlier design pinned every goroutine to its first worker;
--  docs/incidents/2026-05-03-scheduler-3b-multi-worker-race.md is the
--  history, and its root cause (libco built without -DLIBCO_MP) stays
--  fixed.
--
--  ## Two-tier per-worker queue (sub-item 3c)
--
--  Each worker drains from two FIFOs in priority order:
--
--    1. Local — worker-local singly-linked intrusive list, threaded
--       through Goroutine_Record.Next. Same OS thread is *both*
--       producer (YIELDED case-arm appends) and consumer (loop top
--       pops). No protected lock, no allocation per push/pop —
--       the Next field is reused across yields. SPSC by structure.
--    2. Run_Queue.Pop (Idx) — the protected entry family covering
--       (a) the per-worker MPSC Inbox(Idx) for woken goroutines
--           that last ran here or are pinned here,
--       (b) the shared Items FIFO for fresh Spawn'd goroutines and
--           woken ones whose worker is busy, and
--       (c) the shutdown signal.
--
--  YIELDED's hot path is now lock-free; PARKED → Unpark → queue is
--  still protected because the producer can be any task. Splitting
--  the two paths separates the latency-sensitive case (yield, called
--  in tight loops) from the rare case (Unpark, called once per
--  channel/timer wake).
--
--  Local must not starve the other two: a goroutine that yield-loops
--  (a select poll, Gosched spin) would otherwise keep Local non-empty
--  forever, and the worker would never Pop the goroutine it is
--  waiting for once that one sat in this worker's Inbox (unparked by
--  a channel op) or in Items (a fresh spawn while every worker is
--  busy). So before each Local pop the worker reads two lock-free
--  hints (Inbox_Pending, Items_Pending); when either says work is
--  waiting it takes one goroutine with the non-blocking
--  Run_Queue.Take_Ready and appends it to Local's tail, so yielders
--  and woken goroutines take turns in FIFO order. The yield hot path
--  stays lock-free while nothing is waiting.
--
--  ## TLS for Current_Goroutine
--
--  A thread-local slot (vs the earlier Ada.Task_Attributes shape that
--  had RM C.7.2 issues under concurrent Set_Value from N worker
--  tasks). Each Ada task on hosted GNAT is its own OS thread, so each
--  worker reads/writes its own private slot. The slot is reached
--  through Gada.Async.Thread_Local, whose calls work the address out
--  again each time: a plain Thread_Local_Storage variable would be
--  read from the wrong thread once goroutines move between workers
--  (ADR-0014, item 1).
--
--  ## Layering
--
--  This body imports Gada.Async.Context (its peer in Gada.Async,
--  permitted by ADR-0002's runtime layering), System.Multiprocessors
--  for CPU count introspection, and Ada.Containers for the queues.

with Ada.Containers.Doubly_Linked_Lists;
with Ada.Environment_Variables;
with Ada.Finalization;
with Ada.Unchecked_Conversion;
with Ada.Unchecked_Deallocation;
with System.Atomic_Operations.Exchange;
with System.Atomic_Operations.Integer_Arithmetic;
with System.Multiprocessors;

with Ada.Text_IO;
with GNAT.OS_Lib;
with Gada.Async.Context;
with Gada.Async.Thread_Local;
with Gada.Core.Memory;
with Gada.Core.Process;
use type System.Address;

package body Gada.Async.Scheduler is

   --  ## Worker indexing
   --
   --  Workers are numbered 1..Number_Of_CPUs (or whatever Init
   --  receives). Max_Workers is a static upper bound — no realistic
   --  hosted target has 256 cores and Phase 3's scheduler doesn't
   --  oversubscribe (1 worker per CPU). The bound is needed because
   --  the Run_Queue protected uses an entry family `Pop
   --  (Active_Worker_Index)` whose range must be statically known
   --  (entry families can't be discriminated on a runtime value).
   --
   --  Worker_Index 0 is the "Unbound" sentinel, meaning "no worker".
   --  In Goroutine_Record.Pinned_To it says the goroutine is not
   --  pinned, which is the normal case (ADR-0014, item 1); only Pin
   --  sets that field, and then every wake-up goes to that worker's
   --  Inbox. In Last_Worker it says the goroutine has not run yet.
   --  Active_Worker_Index excludes 0 so the Inbox array index and
   --  Worker_Task discriminant are statically valid.

   Max_Workers : constant := 256;
   type Worker_Index is new Natural range 0 .. Max_Workers;
   subtype Active_Worker_Index is Worker_Index range 1 .. Max_Workers;
   Unbound : constant Worker_Index := 0;

   --  ## Goroutine_Record — see file header for the State-machine
   --  contract. pragma Atomic on State is
   --  the seq-cst fence between goroutine-side writes (Yield/Park
   --  → YIELDED/PARKED, Trampoline-tail → DONE) and worker-side
   --  reads (post-Switch_To classification). Worker_Ctx and
   --  Body_Proc go through Run_Queue's protected barriers and don't
   --  need the same treatment.

   type Goroutine_State is (READY, RUNNING, YIELDED, PARKED, DONE);

   --  ## Parking (ADR-0014, item 1)
   --
   --  A goroutine is not bound to a worker, so the moment it becomes
   --  runnable any worker may switch into it. That must not happen
   --  while the worker it is leaving is still saving its registers.
   --  One atomic word per goroutine orders the two sides:
   --
   --    EMPTY     running or runnable, no wake-up owed
   --    PARKING   Park has decided to wait; the switch to the worker
   --              is not finished
   --    PARKED    the worker is back on its own stack: the goroutine
   --              is off every queue and its context is complete
   --    NOTIFIED  an Unpark arrived before the park was complete
   --
   --    Park    EMPTY -> PARKING, then switch to the worker.
   --            NOTIFIED -> EMPTY and return at once: the wake-up it
   --            would wait for has already been given.
   --    worker  after the switch returns: PARKING -> PARKED. If the
   --            word is NOTIFIED instead, set EMPTY and queue the
   --            goroutine itself.
   --    Unpark  PARKED -> EMPTY and queue the goroutine.
   --            EMPTY or PARKING -> NOTIFIED, queueing nothing.
   --            NOTIFIED: nothing to do.
   --
   --  So a goroutine is queued only by whoever moved the word out of
   --  PARKED, or by its own worker, and never before its context is
   --  whole. One Unpark makes one Park return, as before; an Unpark
   --  that comes first is kept, not lost.
   type Park_State is (EMPTY, PARKING, PARKED, NOTIFIED) with Atomic;

   package Park_Words is new System.Atomic_Operations.Exchange (Park_State);

   type Goroutine_Record is record
      Ctx          : Gada.Async.Context.Context :=
                       Gada.Async.Context.Null_Context;
      Body_Proc    : Goroutine_Body := null;
      State        : Goroutine_State := READY;
      pragma Atomic (State);
      Worker_Ctx   : Gada.Async.Context.Context :=
                       Gada.Async.Context.Null_Context;
      --  Worker_Ctx — the address of the worker's own libco context.
      --  Yield/Park reads it to know who to Switch_To back to.
      --  Recorded by the worker right before each Switch_To-into.
      Park_Word    : aliased Park_State := EMPTY;
      --  See "Parking" above.
      Last_Worker  : Worker_Index := Unbound;
      --  The worker that is running the goroutine or last ran it,
      --  written by that worker before each switch into it; Unbound
      --  until its first run. Pin reads it, and so does whoever wakes
      --  the goroutine.
      Pinned_To    : Worker_Index := Unbound;
      pragma Atomic (Pinned_To);
      --  The worker the goroutine is pinned to, or Unbound. Written by
      --  the goroutine itself (Pin, Unpin), read by whoever wakes it.
      Next         : Goroutine_Access := null;
      --  Next — intrusive link for the worker-local YIELDED list
      --  (sub-item 3c). Touched only by the current worker's own
      --  Worker_Task body, after Switch_To has returned control to
      --  the worker — same OS thread reads and writes, no lock
      --  needed. Set to null when the goroutine is not in any list.
      --  A yielding goroutine stays on the worker it yielded on.
      --  Reusable across yields because a goroutine can only be in
      --  *one* of {Local, Inbox(I), Items, executing} at a time.
      Spawn_Closure : System.Address := System.Null_Address;
      --  Opaque per-spawn payload pointer (see Spawn/Closure in the
      --  spec). Set once at Spawn, read once by the goroutine body at
      --  entry via Closure (Current); the scheduler never dereferences
      --  it. Null_Address for no-arg spawns. The body owns the pointed-
      --  at block's lifetime (the generated Go_Worker frees it after
      --  unpacking), so the scheduler does not reclaim it on reap.
      --  Records come from the collector's scanned pool (see the spec),
      --  so a collected payload stays alive while the goroutine waits
      --  to start.
      Local_Storage       : System.Address := System.Null_Address;
      Local_Storage_Final : Storage_Finalizer := null;
      --  Opaque per-goroutine slot + its reclaimer (see the spec's
      --  "Per-goroutine local storage" section). Set/read only through
      --  Set_Local_Storage / Get_Local_Storage, which operate on the
      --  *currently running* goroutine — so these two fields, like
      --  Local/Next, are touched on the goroutine's own OS thread and
      --  need no lock. The finalizer is invoked once, at reap, by
      --  Free_Local_Storage just before the record is deallocated.
   end record;

   procedure Free_Goroutine is
     new Ada.Unchecked_Deallocation
       (Object => Goroutine_Record, Name => Goroutine_Access);

   --  Per-OS-thread "currently running goroutine" pointer. See file
   --  header. The collector does not scan the slot. It is never a
   --  record's only reference: the worker that set it holds the same
   --  pointer in a local variable for as long as the goroutine runs.
   function To_Address is
     new Ada.Unchecked_Conversion (Goroutine_Access, System.Address);
   function To_Goroutine is
     new Ada.Unchecked_Conversion (System.Address, Goroutine_Access);

   function Current_Goroutine return Goroutine_Access is
     (To_Goroutine (Gada.Async.Thread_Local.Get));

   procedure Set_Current_Goroutine (G : Goroutine_Access);

   procedure Set_Current_Goroutine (G : Goroutine_Access) is
   begin
      Gada.Async.Thread_Local.Set (To_Address (G));
   end Set_Current_Goroutine;

   --  Main-task fallback for the local-storage slot (see spec). Used
   --  by Get/Set_Local_Storage whenever Current_Goroutine = null —
   --  i.e. the main Ada task before the first Spawn or after Shutdown,
   --  and any non-worker task. That context is genuinely single-
   --  threaded for the runtime's purposes, so a plain global (no TLS,
   --  no lock) is correct: nothing in GADA races with itself there.
   --  No finalizer is recorded here: main-context state lives for the
   --  whole program, so the one block leaks at exit and the OS
   --  reclaims it — there is no reap point to hang a reclaimer on.
   Main_Local_Storage : System.Address := System.Null_Address;

   --  Run the finalizer (if any) on a goroutine's local-storage slot,
   --  then blank it. Called once per goroutine, immediately before
   --  Free_Goroutine, from every reap path. A goroutine that never
   --  touched local storage has Local_Storage = Null_Address and this
   --  is a no-op.
   procedure Free_Local_Storage (G : Goroutine_Access);
   procedure Free_Local_Storage (G : Goroutine_Access) is
   begin
      if G.Local_Storage /= System.Null_Address
        and then G.Local_Storage_Final /= null
      then
         G.Local_Storage_Final (G.Local_Storage);
         G.Local_Storage := System.Null_Address;
      end if;
   end Free_Local_Storage;

   --  ## Run queue
   --
   --  Single static protected with two layers of state:
   --    1. Items — shared FIFO of fresh spawns, and of woken
   --       goroutines whose last worker is busy computing (any worker
   --       may pop).
   --    2. Inboxes — per-worker MPSC FIFO of woken goroutines that
   --       last ran on that worker or are pinned to it. The owning
   --       worker is the only consumer; any number
   --       of tasks may produce. (YIELDED self-re-injection lives in
   --       the worker task body's Local list — sub-item 3c — and
   --       does not touch this protected.)
   --
   --  The Pop entry is a *family* indexed by Active_Worker_Index:
   --  worker N calls Pop(N), and its barrier is "this worker's Inbox
   --  has an Unpark target, OR the shared Items queue has a fresh
   --  spawn, OR the scheduler is shutting down with no in-flight
   --  goroutines". When new work arrives in Inboxes(5), only Pop(5)'s
   --  barrier becomes true and only worker 5 wakes; when work arrives
   --  in Items, all workers' barriers become true and the runtime
   --  serves one (Ada FIFO).
   --
   --  Sub-item 3c (2026-05-04) split the per-worker queue: the SPSC
   --  YIELDED self-injection bypasses this protected entirely, while
   --  the MPSC Unpark path stays here. The shared Items queue still
   --  serialises every Spawn through the protected lock — closing
   --  that gap (visible as Spawn_NW > Spawn_1W in PERF.md) needs
   --  lock-free queue primitives and is tracked as a future perf
   --  pass, not a sub-item of Phase 3.

   package Goroutine_Lists is new Ada.Containers.Doubly_Linked_Lists
     (Element_Type => Goroutine_Access);

   type Inbox_Array is array (Active_Worker_Index) of Goroutine_Lists.List;

   --  Lock-free "work is waiting" hints for the worker loop (see the
   --  file header, "Two-tier per-worker queue"): the length of each
   --  worker's Inbox and of the shared Items queue. Written only
   --  inside Run_Queue's protected actions, read without the lock by
   --  a worker whose Local list is non-empty. A stale read only
   --  delays the hand-over by one loop iteration (a false "empty"),
   --  or costs one Take_Ready that finds nothing (a false "pending").
   type Pending_Array is array (Active_Worker_Index) of Natural
     with Atomic_Components;
   Inbox_Pending : Pending_Array := [others => 0];
   Items_Pending : Natural := 0 with Atomic;

   --  Telling a worker that is stuck in one goroutine from one that
   --  will be free in a moment costs nothing on the path a switch
   --  takes: the run queue counts each worker's visits (Take_Ready),
   --  and a busy worker that has not come back for longer than the
   --  threshold is taken to be in one long run (Run_Queue.Judge). Two
   --  earlier versions had the worker record something at every
   --  switch: a clock stamp made a yield 4% slower on one worker and
   --  56% slower on eight, and a bare counter still cost a third on
   --  eight (runtime/PERF.md, step 2).
   type Visit_Number is mod 2 ** 32;

   --  The kernel's coarse monotonic clock, in nanoseconds; see
   --  gada_async_clock.c for why not Ada.Real_Time.Clock. It ticks
   --  every 1 to 4 ms, which the threshold below allows for. Read by
   --  wakers only, and only when the worker they want is busy.
   type Stamp is new Long_Long_Integer;

   function Coarse_Monotonic_Ns return Long_Long_Integer
     with Import, Convention => C,
          External_Name => "gada_coarse_monotonic_ns";

   function Now return Stamp is (Stamp (Coarse_Monotonic_Ns));

   --  A woken goroutine waits for the worker it last ran on unless
   --  that worker has been seen busy, without coming back to the run
   --  queue, for longer than this many nanoseconds (Run_Queue.Judge);
   --  then it moves. The default is long (10 ms: a
   --  worker that long in one goroutine is computing, and without the
   --  move everything queued behind it would wait as it did before
   --  goroutines could move at all). It is long because moving is not
   --  yet cheap: goroutines spread over more workers contend on a
   --  channel's lock, a protected object that goes to the kernel when
   --  contended. With the threshold at 100 microseconds worker_pool
   --  took 10 times as long and chan_sync twice (runtime/PERF.md,
   --  step 2). ADR-0014 steps 3 and 6 are what let it come down.
   --  See Set_Move_Threshold in the spec.
   Busy_Threshold : Stamp := 10_000_000 with Atomic;

   --  Thresholds from here up (about 31 years) mean "never move".
   Longest_Threshold : constant Duration := 1.0e9;

   function Move_Threshold_Nanoseconds return Long_Long_Integer is
     (Long_Long_Integer (Busy_Threshold));

   procedure Set_Move_Threshold (After : Duration) is
   begin
      --  Saturate: Duration'Last in nanoseconds is one more than a
      --  Stamp holds once it has been through floating point, and a
      --  negative threshold has no meaning.
      if After <= 0.0 then
         Busy_Threshold := 0;
      elsif After >= Longest_Threshold then
         Busy_Threshold := Stamp'Last;
      else
         Busy_Threshold := Stamp (Long_Long_Float (After) * 1.0e9);
      end if;
   end Set_Move_Threshold;

   --  How often a worker takes from the shared queue ahead of its own
   --  Inbox; see Take_Ready. Go checks its global queue every 61st
   --  pick; this is tighter because nothing steals from an Inbox yet.
   Shared_Period : constant := 8;
   type Visit_Array is array (Active_Worker_Index) of Visit_Number;
   type Seen_At_Array is array (Active_Worker_Index) of Stamp;
   --  Goroutines spawned and not yet reaped. Atomic, outside Run_Queue: a
   --  protected call per finished goroutine made every reap contend with
   --  every idle worker (leaving a protected action re-checks the entry
   --  barriers under the lock). Only the reap that brings it to zero goes
   --  through Run_Queue, which re-checks the barriers that wait for zero.
   type Flight_Count is new Integer with Atomic;
   package Flight_Ops is
     new System.Atomic_Operations.Integer_Arithmetic (Flight_Count);
   In_Flight : aliased Flight_Count := 0;

   protected Run_Queue is
      --  Inject is the public-facing Spawn path; bumps In_Flight and
      --  appends to the shared FIFO Items. Any worker may pop.
      procedure Inject (G : Goroutine_Access);

      --  Inject_Local routes G to a specific worker's MPSC Inbox.
      --  Used only to wake a goroutine that is pinned to that worker.
      --  Does NOT touch In_Flight — the goroutine is still alive,
      --  just changing queues.
      procedure Inject_Local (Idx : Active_Worker_Index;
                              G   : Goroutine_Access);

      --  Inject_Ready queues a woken goroutine that may run anywhere.
      --  Last is the worker it last ran on, and the goroutine goes to
      --  that worker's Inbox unless the worker is stuck in a goroutine
      --  that computes (see Judge and Busy_Threshold): then it goes to
      --  the shared FIFO for whichever worker is free first. A goroutine
      --  that has never run goes to the shared FIFO too. Like
      --  Inject_Local it leaves In_Flight alone.
      procedure Inject_Ready (Last : Worker_Index; G : Goroutine_Access);

      --  Reap is called only by the worker whose atomic decrement
      --  brought In_Flight to zero. It changes nothing; leaving it
      --  re-checks the barriers that wait for zero (Drain, Pop).
      procedure Reap;

      --  Pop is an entry family — each worker calls Pop(its_Idx).
      --  Body prefers the worker's own Inbox, falls through to the
      --  shared FIFO, finally reports Stop=True under shutdown.
      entry Pop (Active_Worker_Index)
        (G : out Goroutine_Access; Stop : out Boolean);

      --  Take_Ready is Pop without the wait: the head of Inbox (Idx),
      --  else the head of Items, else null (with Items ahead of the
      --  Inbox on every Shared_Period-th take). A worker whose Local list
      --  is non-empty calls it so yielders cannot starve woken or
      --  freshly spawned goroutines (see the file header).
      procedure Take_Ready (Idx : Active_Worker_Index;
                            G   : out Goroutine_Access);

      --  Mark_Shutdown is called by Shutdown; subsequent Inject calls
      --  are still legal (a goroutine may spawn a child as part of its
      --  shutdown work) but the worker exits when In_Flight = 0 and
      --  every queue (shared + own Inbox) is empty.
      procedure Mark_Shutdown;

      --  Workers_Started / Workers_Stopped track live worker tasks so
      --  Shutdown can reliably wait for the last one to finish before
      --  returning.
      procedure Worker_Started;
      procedure Worker_Stopped;

      --  Drain blocks until every worker has exited. The combination
      --  Mark_Shutdown + Drain is the join the public Shutdown
      --  procedure exposes.
      entry Drain;

      function Is_Initialised return Boolean;
      procedure Set_Initialised (V : Boolean);

      --  Read-only counters for Live_Goroutines / Live_Workers.
      function Live_Goroutines return Natural;
      function Live_Workers return Natural;

      --  External-waker counter (deadlock detection) and its atomic
      --  "nothing can make progress" snapshot.
      procedure Add_Waker;
      procedure Remove_Waker;
      function Wakers return Natural;
      function Idle_Forever return Boolean;

      --  Reset lifecycle state at Init time. Without this, Shutting_Down
      --  carries across Init/Shutdown cycles and the very next worker
      --  pops Stop=True from an empty-but-shutting-down queue, exiting
      --  before processing the goroutines a fresh Spawn would inject.
      --  Also clears all per-worker Inboxes (paranoid; they should be
      --  empty post-Shutdown but a goroutine that ended in PARKED with
      --  no Unpark would leak otherwise).
      procedure Reset_Lifecycle;

   private
      --  Stuck is True when worker Idx is busy and has not been back
      --  to this queue (Take_Ready, also reached through Pop) for
      --  longer than Busy_Threshold, as far as wakers have seen: the
      --  time counts from the first wake-up that found the worker in
      --  that stretch, so that workers record nothing when they
      --  switch. The first goroutine woken for a worker deep in a long
      --  run therefore still waits for it; the ones woken a threshold
      --  later move. A worker that only cycles through goroutines
      --  that Yield also stays away from the queue while nothing is
      --  pending for it, and looks stuck in the same way; a goroutine
      --  sent to the shared queue for that reason is still picked up
      --  at once, by it or by another worker.
      procedure Judge (Idx : Active_Worker_Index; Stuck : out Boolean);

      Items          : Goroutine_Lists.List;
      Inboxes        : Inbox_Array;
      --  What Stuck last saw of each worker.
      Visits         : Visit_Array := [others => 0];
      Seen_Visit     : Visit_Array := [others => 0];
      Seen_At        : Seen_At_Array := [others => 0];
      Shutting_Down  : Boolean := False;
      Workers_Active : Natural := 0;
      Initialised    : Boolean := False;
      N_Wakers       : Natural := 0;
   end Run_Queue;

   protected body Run_Queue is

      procedure Inject (G : Goroutine_Access) is
      begin
         Flight_Ops.Atomic_Add (In_Flight, 1);
         Items.Append (G);
         Items_Pending := Natural (Items.Length);
      end Inject;

      procedure Inject_Local (Idx : Active_Worker_Index;
                              G   : Goroutine_Access) is
      begin
         Inboxes (Idx).Append (G);
         Inbox_Pending (Idx) := Natural (Inboxes (Idx).Length);
      end Inject_Local;

      procedure Inject_Ready (Last : Worker_Index; G : Goroutine_Access) is
         Stuck : Boolean := False;
      begin
         if Last /= Unbound then
            Judge (Last, Stuck);
         end if;
         if Last = Unbound or else Stuck then
            Items.Append (G);
            Items_Pending := Natural (Items.Length);
         else
            Inboxes (Last).Append (G);
            Inbox_Pending (Last) := Natural (Inboxes (Last).Length);
         end if;
      end Inject_Ready;

      procedure Judge (Idx : Active_Worker_Index; Stuck : out Boolean) is
         Threshold : constant Stamp := Busy_Threshold;
         Time      : Stamp;
      begin
         if Pop (Idx)'Count > 0 then
            Stuck := False;     --  waiting for work: it takes this at once
         elsif Threshold = 0 then
            Stuck := True;      --  "busy at all" is enough
         else
            Time := Now;
            if Visits (Idx) /= Seen_Visit (Idx) then
               --  It has been back since anybody looked: note when
               --  this stretch was first seen.
               Seen_Visit (Idx) := Visits (Idx);
               Seen_At (Idx)    := Time;
               Stuck := False;
            else
               Stuck := Time - Seen_At (Idx) > Threshold;
            end if;
         end if;
      end Judge;

      procedure Reap is
      begin
         null;  --  In_Flight reached zero: this re-checks the barriers
      end Reap;

      entry Pop (for Idx in Active_Worker_Index)
        (G : out Goroutine_Access; Stop : out Boolean)
        when not Inboxes (Idx).Is_Empty
          or else not Items.Is_Empty
          or else (Shutting_Down and then In_Flight = 0)
      is
      begin
         --  The barrier admits us with work queued or for shutdown;
         --  no work means the shutdown case.
         Take_Ready (Idx, G);
         Stop := G = null;
      end Pop;

      procedure Take_Ready (Idx : Active_Worker_Index;
                            G   : out Goroutine_Access) is
      begin
         G := null;
         --  Visits counts this worker's takes; Judge reads it too. The
         --  Inbox comes first, except on every Shared_Period-th take:
         --  a worker whose Inbox is refilled at each pop (two
         --  goroutines handing a turn back and forth on it) would
         --  otherwise never look at the shared queue, and a goroutine
         --  waiting there would starve while the other workers are
         --  busy.
         Visits (Idx) := Visits (Idx) + 1;
         if not Items.Is_Empty
           and then (Visits (Idx) mod Shared_Period = 0
                     or else Inboxes (Idx).Is_Empty)
         then
            G := Items.First_Element;
            Items.Delete_First;
            Items_Pending := Natural (Items.Length);
         elsif not Inboxes (Idx).Is_Empty then
            G := Inboxes (Idx).First_Element;
            Inboxes (Idx).Delete_First;
            Inbox_Pending (Idx) := Natural (Inboxes (Idx).Length);
         end if;
      end Take_Ready;

      procedure Mark_Shutdown is
      begin
         Shutting_Down := True;
      end Mark_Shutdown;

      procedure Worker_Started is
      begin
         Workers_Active := @ + 1;
      end Worker_Started;

      procedure Worker_Stopped is
      begin
         Workers_Active := @ - 1;
      end Worker_Stopped;

      entry Drain when Workers_Active = 0 is
      begin
         null;
         --  No state to mutate; the entry guard *is* the wait.
      end Drain;

      function Is_Initialised return Boolean is (Initialised);

      function Live_Goroutines return Natural is (Natural (In_Flight));
      function Live_Workers return Natural is (Workers_Active);

      procedure Add_Waker is
      begin
         N_Wakers := @ + 1;
      end Add_Waker;

      procedure Remove_Waker is
      begin
         N_Wakers := @ - 1;
      end Remove_Waker;

      function Wakers return Natural is (N_Wakers);

      function Idle_Forever return Boolean is
        (In_Flight = 0 and then N_Wakers = 0);

      procedure Set_Initialised (V : Boolean) is
      begin
         Initialised := V;
      end Set_Initialised;

      procedure Reset_Lifecycle is
      begin
         Shutting_Down := False;
         In_Flight := 0;
         while not Items.Is_Empty loop
            Items.Delete_First;
         end loop;
         Items_Pending := 0;
         for Idx in Active_Worker_Index loop
            while not Inboxes (Idx).Is_Empty loop
               Inboxes (Idx).Delete_First;
            end loop;
            Inbox_Pending (Idx) := 0;
         end loop;
         Visits := [others => 0];
         Seen_Visit := [others => 0];
         Seen_At := [others => 0];
      end Reset_Lifecycle;

   end Run_Queue;

   --  ## Trampoline body for goroutines
   --
   --  Runs on the goroutine's libco stack. The Spawn'd Body_Proc is
   --  dispatched here; on its natural return we set State => DONE before
   --  letting the Gada.Async.Context tail-stub bounce back to the worker.
   --  Reads Current_Goroutine at entry, on the thread of the worker
   --  that just Switch_To'd into it.

   Unhandled_Hook : Unhandled_Handler := null;
   pragma Atomic (Unhandled_Hook);

   procedure Set_Unhandled_Handler (H : Unhandled_Handler) is
   begin
      Unhandled_Hook := H;
   end Set_Unhandled_Handler;

   --  Hand E to the installed handler (Gada.Core.Process.Unhandled by
   --  default). Anything the handler itself raises is dropped here, for
   --  the same no-unwinding-into-libco reason.
   procedure Report_Unhandled (E : Ada.Exceptions.Exception_Occurrence);

   procedure Report_Unhandled (E : Ada.Exceptions.Exception_Occurrence) is
      H : constant Unhandled_Handler := Unhandled_Hook;
   begin
      if H /= null then
         H (E);
      else
         Gada.Core.Process.Unhandled (E);
      end if;
   exception
      when others =>
         null;
   end Report_Unhandled;

   --  Run a goroutine body. An exception escaping it is a Go panic or
   --  runtime error nothing recovered; Go ends the program there, so
   --  it is reported (and the process ended) from this handler. It must
   --  not propagate: Goroutine_Trampoline is libco's C entry and
   --  unwinding across the C ABI is undefined (the same constraint
   --  Gada.Async.Context.Trampoline documents). See
   --  Set_Unhandled_Handler in the spec.
   procedure Run_Body (Body_Proc : Goroutine_Body);

   procedure Run_Body (Body_Proc : Goroutine_Body) is
   begin
      Body_Proc.all;
   exception
      when E : others =>
         Report_Unhandled (E);
   end Run_Body;

   procedure Goroutine_Trampoline;

   procedure Goroutine_Trampoline is
      G : constant Goroutine_Access := Current_Goroutine;
   begin
      if G /= null and then G.Body_Proc /= null then
         Run_Body (G.Body_Proc);
         --  Reached when the body returned, or when the report did not
         --  end the process (a test seam): State := DONE lets the
         --  worker reap cleanly instead of hitting its unexpected-
         --  state arm, which would deadlock Drain.
         G.State := DONE;
      end if;
   end Goroutine_Trampoline;

   --  ## Worker task
   --
   --  Each Worker_Task carries its Idx as a discriminant so it can call
   --  Run_Queue.Pop (Idx) on the right entry family instance and
   --  Inject_Local (Idx, G) on the right inbox.

   task type Worker_Task (Idx : Active_Worker_Index);

   --  Test seam; see Set_Parking_Hook in the spec.
   The_Parking_Hook : Parking_Hook := null;
   pragma Atomic (The_Parking_Hook);

   procedure Set_Parking_Hook (Hook : Parking_Hook) is
   begin
      The_Parking_Hook := Hook;
   end Set_Parking_Hook;

   --  Queue a goroutine that is off every queue and whose context is
   --  complete: on its worker's Inbox when pinned, else wherever
   --  Run_Queue.Inject_Ready puts it.
   procedure Make_Ready (G : Goroutine_Access);

   procedure Make_Ready (G : Goroutine_Access) is
      Bound : constant Worker_Index := G.Pinned_To;
   begin
      G.State := READY;
      if Bound = Unbound then
         Run_Queue.Inject_Ready (G.Last_Worker, G);
      else
         Run_Queue.Inject_Local (Bound, G);
      end if;
   end Make_Ready;

   --  ## Collector registration of worker threads
   --
   --  Goroutines allocate collected memory (slices, maps) and keep
   --  pointers to it on their stacks, all on worker threads. libgc
   --  stops and scans only threads registered with it, and GNAT creates
   --  task threads with plain pthread_create, which libgc does not
   --  intercept — so each worker registers itself for as long as it
   --  runs. A controlled guard, so the thread is unregistered however
   --  the task body ends: libgc would otherwise go on trying to stop a
   --  thread that no longer exists.
   type Collector_Registration is
     new Ada.Finalization.Limited_Controlled with null record;

   overriding procedure Initialize (R : in out Collector_Registration);
   overriding procedure Finalize (R : in out Collector_Registration);

   overriding procedure Initialize (R : in out Collector_Registration) is
      pragma Unreferenced (R);
   begin
      Gada.Core.Memory.Register_Thread;
   end Initialize;

   overriding procedure Finalize (R : in out Collector_Registration) is
      pragma Unreferenced (R);
   begin
      Gada.Core.Memory.Unregister_Thread;
   end Finalize;

   task body Worker_Task is
      Registration : Collector_Registration;
      pragma Unreferenced (Registration);

      --  Worker-local SPSC list of the goroutines that yielded on
      --  this worker. Same OS thread is both producer (YIELDED case-arm
      --  below) and consumer (loop top); no protected lock needed.
      --  Singly-linked intrusive via Goroutine_Record.Next; head and
      --  tail tracked here so push-back is O(1) without array growth.
      Local_Head : Goroutine_Access := null;
      Local_Tail : Goroutine_Access := null;

      G    : Goroutine_Access;
      Stop : Boolean;
   begin
      loop
         if Local_Head /= null then
            --  Drain the worker-local YIELDED list. Cheap path: no
            --  protected call, no allocation, just two pointer moves
            --  — unless the lock-free hints say a goroutine waits in
            --  our Inbox or in Items. Then move one of those to
            --  Local's tail first: a goroutine yield-looping until
            --  another goroutine makes progress keeps Local non-empty
            --  forever, and if that other goroutine sat in our Inbox
            --  (Unpark'd by a channel op) or in Items, skipping the
            --  queues starved it — a livelock (a select-polling
            --  receiver spun while the sender it had just unparked
            --  never ran; lang_chan_stream).
            if Inbox_Pending (Idx) > 0 or else Items_Pending > 0 then
               Run_Queue.Take_Ready (Idx, G);
               if G /= null then
                  G.Next := null;
                  Local_Tail.Next := G;
                  Local_Tail := G;
               end if;
            end if;
            G := Local_Head;
            Local_Head := G.Next;
            if Local_Head = null then
               Local_Tail := null;
            end if;
            G.Next := null;
            Stop := False;
         else
            Run_Queue.Pop (Idx) (G, Stop);
            exit when Stop;
         end if;

         G.Last_Worker := Idx;
         G.Worker_Ctx := Gada.Async.Context.Active;
         Set_Current_Goroutine (G);

         G.State := RUNNING;
         Gada.Async.Context.Switch_To (G.Ctx);

         Set_Current_Goroutine (null);

         case G.State is
            when YIELDED =>
               G.State := READY;
               --  Append to the worker-local list. Same OS thread did
               --  the Switch_To; there is no other writer. O(1) tail
               --  insert via the intrusive Next field — no allocation
               --  per yield (the previous shape called Run_Queue's
               --  protected Inject_Local, which serialised every
               --  yield through the shared scheduler lock).
               G.Next := null;
               if Local_Tail = null then
                  Local_Head := G;
               else
                  Local_Tail.Next := G;
               end if;
               Local_Tail := G;
            when PARKED =>
               --  The switch is complete, so the park can be
               --  committed (see "Parking"). After a successful
               --  commit another worker may already be running G:
               --  it must not be touched again here.
               declare
                  Hook  : constant Parking_Hook := The_Parking_Hook;
                  Prior : aliased Park_State := PARKING;
               begin
                  if Hook /= null then
                     Hook.all;
                  end if;
                  if not Park_Words.Atomic_Compare_And_Exchange
                    (G.Park_Word, Prior, PARKED)
                  then
                     --  An Unpark came while G was switching out.
                     G.Park_Word := EMPTY;
                     Make_Ready (G);
                  end if;
               end;
            when DONE =>
               Free_Local_Storage (G);
               Gada.Async.Context.Free (G.Ctx);
               Free_Goroutine (G);
               if Flight_Ops.Atomic_Fetch_And_Subtract (In_Flight, 1) = 1
               then
                  Run_Queue.Reap;
               end if;
            when others =>
               --  RUNNING here would mean libco returned without any
               --  of our writes firing — impossible under the
               --  cooperative protocol.
               raise Program_Error
                 with "Gada.Async.Scheduler: goroutine returned in"
                      & " unexpected state " & G.State'Image;
         end case;
      end loop;
      Run_Queue.Worker_Stopped;
   --  LCOV_EXCL_START — a worker has no business raising. If one does,
   --  the task would end without a word and Shutdown would wait for it
   --  for ever, which is how the bug that prompted this handler showed
   --  itself. End the program instead, as Go does on a runtime fault.
   --  Not reachable from a test without planting a fault in the loop
   --  above.
   exception
      when E : others =>
         begin
            Ada.Text_IO.Put_Line
              (Ada.Text_IO.Standard_Error,
               "fatal error: gada: a scheduler worker ended with "
               & Ada.Exceptions.Exception_Information (E));
         exception
            when others =>
               null;  --  the exit below must happen whatever this did
         end;
         GNAT.OS_Lib.OS_Exit (2);
   --  LCOV_EXCL_STOP
   end Worker_Task;

   type Worker_Access is access Worker_Task;
   type Worker_Array is array (Active_Worker_Index range <>)
     of Worker_Access;
   type Worker_Array_Access is access Worker_Array;

   --  Worker pool. Sized at Init, torn down at Shutdown. Setting to
   --  null at Shutdown lets Boehm's GC reclaim the array storage; the
   --  individual Worker_Task objects are similarly handled by the GC
   --  once the runtime declares them terminated.
   The_Workers : Worker_Array_Access := null;

   --  ## Public-API implementations

   --  Set_Default_Workers override for Init (Workers => 0); 0 means
   --  Number_Of_CPUs. Written only from the main task (GOMAXPROCS).
   Requested_Workers : Natural := 0;

   procedure Set_Default_Workers (N : Natural) is
   begin
      Requested_Workers := N;
   end Set_Default_Workers;

   --  GOMAXPROCS from the environment, as Go reads it at start-up:
   --  a positive decimal number, capped at Max_Workers. Anything else
   --  (unset, empty, zero, not a number) is 0, meaning "not given",
   --  which is also how Go treats a value it cannot use.
   function Workers_From_Environment return Natural;

   function Workers_From_Environment return Natural is
      package Env renames Ada.Environment_Variables;
      Name  : constant String := "GOMAXPROCS";
      Text  : constant String :=
        (if Env.Exists (Name) then Env.Value (Name) else "");
      Value : Natural := 0;
      Digit : Natural;
   begin
      for C of Text loop
         if C not in '0' .. '9' then
            return 0;
         end if;
         Digit := Character'Pos (C) - Character'Pos ('0');
         Value := Natural'Min (Max_Workers, Value * 10 + Digit);
      end loop;
      return Value;
   end Workers_From_Environment;

   function Default_Workers return Positive is
      From_Environment : constant Natural :=
        (if Requested_Workers = 0 then Workers_From_Environment else 0);
   begin
      if Requested_Workers /= 0 then
         return Requested_Workers;
      elsif From_Environment /= 0 then
         return From_Environment;
      else
         return Positive (System.Multiprocessors.Number_Of_CPUs);
      end if;
   end Default_Workers;

   function Is_Running return Boolean is (Run_Queue.Is_Initialised);

   procedure Init (Workers : Natural := 0) is
      Effective_Workers : constant Active_Worker_Index :=
        (if Workers = 0
         then Active_Worker_Index (Default_Workers)
         else Active_Worker_Index (Workers));
   begin
      if Run_Queue.Is_Initialised then
         raise Program_Error
           with "Gada.Async.Scheduler.Init called twice without Shutdown";
      end if;
      --  The collector must be initialised, with thread registration
      --  enabled, before the first worker registers (and from the main
      --  thread, which this is); see Collector_Registration.
      Gada.Core.Memory.Initialize;
      Run_Queue.Reset_Lifecycle;
      Run_Queue.Set_Initialised (True);
      The_Workers := new Worker_Array (1 .. Effective_Workers);

      --  Bump Workers_Active *before* allocating each task so a Shutdown
      --  that fires before that task gets CPU time still waits — the
      --  Drain entry guard is Workers_Active = 0, and a worker that
      --  hasn't started yet (so Worker_Started hasn't run) would have
      --  let the guard fire prematurely. Worker_Stopped runs at the
      --  tail of Worker_Task and balances each bump.
      --
      --  Roll back the lifecycle counters if a task allocation
      --  itself raises (Storage_Error on a tight task-storage budget,
      --  Tasking_Error on policy mismatch). The just-bumped-but-not-
      --  allocated counter is undone with Worker_Stopped; any
      --  successfully-allocated workers are sent the Mark_Shutdown +
      --  Drain shutdown sequence so they exit their loops cleanly.
      begin
         for I in 1 .. Effective_Workers loop
            Run_Queue.Worker_Started;
            The_Workers (I) := new Worker_Task (Idx => I);
         end loop;
      exception
         --  LCOV_EXCL_START — rollback when `new Worker_Task` fails;
         --  see runtime/COVERAGE.md (gada-async-scheduler, Init).
         when others =>
            Run_Queue.Worker_Stopped;
            Run_Queue.Mark_Shutdown;
            Run_Queue.Drain;
            The_Workers := null;
            Run_Queue.Set_Initialised (False);
            raise;
         --  LCOV_EXCL_STOP
      end;
   end Init;

   function Spawn (Body_Proc : Goroutine_Body) return Goroutine_Id is
   begin
      --  No-arg form: delegate to the closure-carrying impl with a null
      --  payload so there is exactly one Spawn body to maintain.
      return Spawn (Body_Proc, System.Null_Address);
   end Spawn;

   function Spawn
     (Body_Proc : Goroutine_Body;
      Closure   : System.Address) return Goroutine_Id
   is
      G : Goroutine_Access;
   begin
      --  Check Init before allocating: the record's pool initialises the
      --  collector, which must not happen on a task that may end. Make
      --  failing below would leak the record, so it is freed there
      --  before re-raising.
      if not Run_Queue.Is_Initialised then
         raise Program_Error
           with "Gada.Async.Scheduler.Spawn called before Init";
      end if;
      G := new Goroutine_Record;
      G.Body_Proc     := Body_Proc;
      G.Spawn_Closure := Closure;
      G.State         := READY;
      begin
         --  256 KB: empirically large enough for nested protected
         --  operations called from inside a goroutine body — Send
         --  on a buffered channel involves Channel_State.Try_
         --  Buffered_Send → Run_Queue.Inject_Local across two
         --  protecteds, and GNAT's protected-cleanup-handler frames
         --  add up. The 64 KB default from Gada.Async.Context.Make
         --  was tight enough that channel-driven goroutines blew
         --  Storage_Error on Apple-arm64. Phase 4's stack-pooling
         --  follow-up may reduce per-cothread footprint via
         --  growable stacks; 256 KB × N goroutines is the v1 bound.
         Gada.Async.Context.Make
           (C           => G.Ctx,
            Entry_Point => Goroutine_Trampoline'Access,
            Stack_Size  => 256 * 1024);
      exception
         --  LCOV_EXCL_START — leak guard when Make fails; see
         --  runtime/COVERAGE.md (gada-async-scheduler, Spawn).
         when others =>
            Free_Goroutine (G);
            raise;
         --  LCOV_EXCL_STOP
      end;
      Run_Queue.Inject (G);
      return (Ref => G);
   end Spawn;

   function Current return Goroutine_Id is
   begin
      --  TLS lookup; Current_Goroutine is null on tasks that have
      --  not been switched-into-via-libco (main task, the test
      --  harness's own task, etc.). Returning No_Goroutine on those
      --  paths matches Park / Yield's no-op contract for non-
      --  goroutine context — generated code can call Current
      --  unconditionally and feed the result to Unpark, which itself
      --  no-ops on No_Goroutine.
      return (Ref => Current_Goroutine);
   end Current;

   function Closure (G : Goroutine_Id) return System.Address is
   begin
      if G.Ref = null then
         --  No_Goroutine handle: documented Null_Address result, so
         --  generated code can call Closure (Current) unconditionally.
         return System.Null_Address;
      else
         return G.Ref.Spawn_Closure;
      end if;
   end Closure;

   function Get_Local_Storage return System.Address is
   begin
      --  Same TLS lookup as Current. In a goroutine, hand back that
      --  goroutine's slot; outside one (main task, non-worker task)
      --  fall back to the single main-context global.
      if Current_Goroutine = null then
         return Main_Local_Storage;
      else
         return Current_Goroutine.Local_Storage;
      end if;
   end Get_Local_Storage;

   procedure Set_Local_Storage
     (Addr      : System.Address;
      Finalizer : Storage_Finalizer := null)
   is
   begin
      if Current_Goroutine = null then
         --  Main context: record only the address. Main-context state
         --  is never reaped (see Main_Local_Storage), so the finalizer
         --  has no call site and is intentionally dropped here.
         Main_Local_Storage := Addr;
      else
         Current_Goroutine.Local_Storage       := Addr;
         Current_Goroutine.Local_Storage_Final := Finalizer;
      end if;
   end Set_Local_Storage;

   procedure Yield is
      G : constant Goroutine_Access := Current_Goroutine;
   begin
      if G = null then
         --  Called from a non-goroutine context (main task before
         --  Spawn, or a non-worker task post-Init). Documented no-op.
         return;
      end if;
      G.State := YIELDED;
      Gada.Async.Context.Switch_To (G.Worker_Ctx);
   end Yield;

   procedure Park is
      G     : constant Goroutine_Access := Current_Goroutine;
      Prior : aliased Park_State := EMPTY;
   begin
      if G = null then
         --  Called from a non-goroutine context. Documented no-op so
         --  generated code can call Park unconditionally.
         return;
      end if;
      if not Park_Words.Atomic_Compare_And_Exchange
        (G.Park_Word, Prior, PARKING)
      then
         --  NOTIFIED: the Unpark this Park would wait for has already
         --  happened. Only this goroutine moves the word out of
         --  NOTIFIED, so a plain store is enough.
         G.Park_Word := EMPTY;
         return;
      end if;
      G.State := PARKED;
      Gada.Async.Context.Switch_To (G.Worker_Ctx);
      --  Resumed, possibly on another worker's thread: whoever woke us
      --  queued us, a worker popped us, stamped State => RUNNING and
      --  switched in. Nothing read from the thread before the switch
      --  may be used from here on.
   end Park;

   --  One attempt at Unpark's job on a goroutine's park word; False
   --  when a compare-and-swap lost a race and the word must be read
   --  again. Written so that no line runs only on that failure: which
   --  runs lose a race is a matter of timing, and line coverage must
   --  not depend on it.
   function Unpark_Settled (G : Goroutine_Access) return Boolean;

   function Unpark_Settled (G : Goroutine_Access) return Boolean is
      Seen : aliased Park_State := G.Park_Word;
      Won  : Boolean;
   begin
      case Seen is
         when EMPTY | PARKING =>
            --  Not parked yet (or not completely): leave the wake-up
            --  for Park or for the worker to find.
            Won := Park_Words.Atomic_Compare_And_Exchange
              (G.Park_Word, Seen, NOTIFIED);
            return Won;
         when PARKED =>
            Won := Park_Words.Atomic_Compare_And_Exchange
              (G.Park_Word, Seen, EMPTY);
            if Won then
               Make_Ready (G);
            end if;
            return Won;
         when NOTIFIED =>
            return True;
      end case;
   end Unpark_Settled;

   procedure Unpark (G : Goroutine_Id) is
   begin
      if G.Ref = null then
         --  No_Goroutine handle; documented no-op.
         return;
      end if;
      loop
         exit when Unpark_Settled (G.Ref);
      end loop;
   end Unpark;

   procedure Pin is
      G : constant Goroutine_Access := Current_Goroutine;
   begin
      if G /= null then
         G.Pinned_To := G.Last_Worker;
      end if;
   end Pin;

   procedure Unpin is
      G : constant Goroutine_Access := Current_Goroutine;
   begin
      if G /= null then
         G.Pinned_To := Unbound;
      end if;
   end Unpin;

   procedure Enter_Syscall is
   begin
      --  Park-equivalent. See spec for why the symbol is separate.
      --  The actual blocking work happens elsewhere — this body is
      --  just the goroutine-side suspension point; an external task
      --  must Exit_Syscall (G) when the work completes.
      Park;
   end Enter_Syscall;

   procedure Exit_Syscall (G : Goroutine_Id) is
   begin
      --  Unpark-equivalent. Called from the helper thread (Phase 4)
      --  or test main task that performed the blocking work.
      Unpark (G);
   end Exit_Syscall;

   procedure Shutdown is
   begin
      if not Run_Queue.Is_Initialised then
         return;  --  idempotent half-init / half-teardown
      end if;
      Run_Queue.Mark_Shutdown;
      Run_Queue.Drain;
      Run_Queue.Set_Initialised (False);
      The_Workers := null;
   end Shutdown;

   function Live_Goroutines return Natural is
   begin
      return Run_Queue.Live_Goroutines;
   end Live_Goroutines;

   function Live_Workers return Natural is
   begin
      return Run_Queue.Live_Workers;
   end Live_Workers;

   --  Written only by the generated main's prologue / tests.
   Detect_Deadlock : Boolean := False;
   pragma Atomic (Detect_Deadlock);

   procedure Set_Deadlock_Detection (On : Boolean) is
   begin
      Detect_Deadlock := On;
   end Set_Deadlock_Detection;

   procedure Add_Waker is
   begin
      Run_Queue.Add_Waker;
   end Add_Waker;

   procedure Remove_Waker is
   begin
      Run_Queue.Remove_Waker;
   end Remove_Waker;

   function Pending_Wakers return Natural is (Run_Queue.Wakers);

   function No_Progress_Possible return Boolean is
     (Detect_Deadlock and then Run_Queue.Idle_Forever);

   procedure Report_Deadlock is
   begin
      Ada.Text_IO.Flush (Ada.Text_IO.Standard_Output);
      Ada.Text_IO.Put_Line
        (Ada.Text_IO.Standard_Error,
         "fatal error: all goroutines are asleep - deadlock!");
      Gada.Core.Process.Finish (Gada.Core.Process.Panic_Exit_Status);
   end Report_Deadlock;

   protected body Gate is
      procedure Open is
      begin
         Opened := True;
      end Open;

      entry Wait when Opened is
      begin
         Opened := False;
      end Wait;
   end Gate;

   procedure Notify (W : in out Main_Waiter) is
   begin
      if W.Waiting > 0 then
         W.G.Open;
      end if;
   end Notify;

   --  Attempts before the sleep: a busy channel usually becomes ready
   --  sooner than a sleep and a wake-up take.
   Main_Spin : constant := 200;

   procedure Main_Block (W : in out Main_Waiter) is
   begin
      loop
         for I in 0 .. Main_Spin loop
            if Try then
               return;
            end if;
         end loop;
         --  Suspect a deadlock only on two observations separated by
         --  a failed re-poll (see the spec).
         if No_Progress_Possible then
            exit when Try;
            if No_Progress_Possible then
               Report_Deadlock;
               return;  --  only reached under a test exit handler
            end if;
         end if;
         --  Announce the wait, then try again: a change made before the
         --  announcement is seen here, and one made after it opens the
         --  gate.
         Waiter_Ops.Atomic_Add (W.Waiting, 1);
         if Try then
            Waiter_Ops.Atomic_Subtract (W.Waiting, 1);
            return;
         end if;
         select
            W.G.Wait;
         or
            delay Main_Poll_Interval;
         end select;
         Waiter_Ops.Atomic_Subtract (W.Waiting, 1);
      end loop;
   end Main_Block;

   procedure Block_Forever is
      function Never return Boolean;
      function Never return Boolean is
      begin
         return False;
      end Never;
      procedure Wait is new Main_Block (Never);
      Nobody : Main_Waiter;
   begin
      if Current_Goroutine = null then
         Wait (Nobody);  --  returns only under a test exit handler
         return;
      end if;
      --  LCOV_EXCL_START — never returns, so no test can run it and
      --  finish; see runtime/COVERAGE.md (gada-async-scheduler,
      --  Block_Forever).
      loop
         Park;  --  nothing ever unparks it
      end loop;
   end Block_Forever;
   --  LCOV_EXCL_STOP

end Gada.Async.Scheduler;
