--  Gada.Async.Scheduler body — M:N over a fixed pool of Ada tasks.
--
--  The design is ADR-0014 (scheduler v2). What is built so far:
--
--    * a pool of worker tasks, one per processor, sized by
--      GOMAXPROCS or System.Multiprocessors.Number_Of_CPUs
--      (overridable via Init (Workers => N)),
--    * a run ring per processor that its worker pushes to and pops
--      from without a lock, and that other workers steal half of
--      (Gada.Async.Run_Ring),
--    * one global queue under a short lock, for goroutines made
--      runnable by tasks that are not workers and for what does not
--      fit a ring,
--    * workers that sleep when there is nothing to run and are woken
--      one at a time (Gada.Async.Idle),
--    * Spawn / Yield / Init / Shutdown / Park / Unpark / Pin.
--
--  ## State-machine contract (the load-bearing invariant)
--
--  A goroutine yields control to its worker via cooperative Switch_To.
--  libco's co_switch is opaque — there is no in-band signal that says
--  "I yielded vs I'm done vs I parked". So both sides write to the
--  goroutine's State enum *before* switching, and the worker reads it
--  *after* Switch_To returns:
--
--    READY    — queued, waiting to run
--    RUNNING  — worker switched in, currently on the libco stack
--    YIELDED  — Yield wrote this then Switch_To'd back to the worker;
--               the worker queues it again
--    PARKED   — Park wrote this then Switch_To'd back; the worker
--               commits the park (see "Parking" below) and leaves G
--               off every queue until an Unpark queues it
--    DONE     — Trampoline-tail wrote this when the body returned
--               naturally (see Gada.Async.Context's tail-stub); the
--               worker reaps the goroutine.
--
--  Without the State write the worker would have no way to tell
--  yielded-resume from finished-reap from parked-suspend.
--
--  ## Where a runnable goroutine goes (ADR-0014, items 1 to 3)
--
--  A goroutine is not tied to a worker. Whoever makes one runnable
--  queues it where that is cheapest (Make_Ready):
--
--    * A goroutine that spawns or wakes another puts it in Run_Next
--      of the processor it is running on, to run next: no lock, and
--      the data the two share is likely in that processor's cache.
--      The previous occupant moves to the tail of the ring.
--    * A task that is not a worker (the main task, the timer
--      service) has no ring and uses the global queue.
--    * A goroutine that yields goes to the tail of its own ring.
--    * A full ring overflows to the global queue.
--    * A pinned goroutine (Pin) goes to the pinned list of its own
--      processor, which nobody steals from.
--
--  A worker with nothing in its own queues steals half of another
--  ring, or the Run_Next of a processor that is stuck in one
--  goroutine. So a goroutine queued behind a worker that is busy for a
--  long time does not wait for it, which it did before this design.
--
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
--    * Only the thread that currently runs a processor pushes to its
--      ring. That thread is the worker, or a goroutine the worker
--      switched into; Last_Worker of the running goroutine names it.
--
--  The earlier designs are in docs/incidents/2026-05-03-scheduler-3b-
--  multi-worker-race.md (every goroutine bound to its first worker)
--  and in runtime/PERF.md, "Scheduler v2, step 2" (one protected run
--  queue with an inbox per worker and a move threshold).
--
--  ## Fairness
--
--  A ring is first in, first out, so goroutines that yield take
--  turns with the ones woken or spawned on the same processor. The
--  global queue would starve behind a ring that never empties, so
--  every Global_Period-th pick looks there first (Go's 61).
--
--  ## Sleeping and waking
--
--  Find_Runnable follows the loop in the spec of Gada.Async.Idle, to
--  the letter: that loop is what `make modelcheck` checks, and this
--  body, which calls the Ada runtime, cannot be checked itself.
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
--  This body imports its peers in Gada.Async (permitted by ADR-0002's
--  runtime layering) and System.Multiprocessors for the CPU count.

with Ada.Environment_Variables;
with Ada.Finalization;
with Ada.Unchecked_Conversion;
with Ada.Unchecked_Deallocation;
with System.Multiprocessors;

with Ada.Text_IO;
with GNAT.OS_Lib;
with Interfaces; use Interfaces;
with Gada.Async.Atomics; use Gada.Async.Atomics;
with Gada.Async.Context;
with Gada.Async.Futex;
with Gada.Async.Idle;
with Gada.Async.Locks;
with Gada.Async.Park_Word;
with Gada.Async.Run_Ring;
with Gada.Async.Thread_Local;
with Gada.Core.Memory;
with Gada.Core.Process;
use type System.Address;

package body Gada.Async.Scheduler is

   --  ## Worker indexing
   --
   --  Workers, and the processors they run, are numbered 1 .. N, N
   --  being what Init received. Max_Workers is a static upper bound
   --  (the processor array is static).
   --
   --  Worker_Index 0 is the "Unbound" sentinel, meaning "no worker".
   --  In Goroutine_Record.Pinned_To it says the goroutine is not
   --  pinned, which is the normal case; only Pin sets that field. In
   --  Last_Worker it says the goroutine has not run yet. As the
   --  "From" of Make_Ready it says the caller is not on a worker.

   Max_Workers : constant := Idle.Max_Workers;
   type Worker_Index is new Natural range 0 .. Max_Workers;
   subtype Active_Worker_Index is Worker_Index range 1 .. Max_Workers;
   Unbound : constant Worker_Index := 0;

   --  ## Goroutine_Record — see file header for the State-machine
   --  contract. pragma Atomic on State is
   --  the seq-cst fence between goroutine-side writes (Yield/Park
   --  → YIELDED/PARKED, Trampoline-tail → DONE) and worker-side
   --  reads (post-Switch_To classification). The other fields are
   --  written before the goroutine is queued and read after it is
   --  taken off, and the queues order the two.

   type Goroutine_State is (READY, RUNNING, YIELDED, PARKED, DONE);

   --  ## Parking (ADR-0014, item 1)
   --
   --  A goroutine is not bound to a worker, so the moment it becomes
   --  runnable any worker may switch into it. That must not happen
   --  while the worker it is leaving is still saving its registers.
   --  One atomic word per goroutine orders Park, the worker's commit
   --  after the switch, and Unpark: Gada.Async.Park_Word, which has
   --  the states and the rules and is model-checked. A goroutine is
   --  queued only by the party that package tells to, and never
   --  before its context is whole.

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
      Parking      : Park_Word.Word;
      --  See "Parking" above. Reset by Spawn.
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
      --  Intrusive link for the two kinds of list a goroutine can be
      --  on, the global queue and a processor's pinned list (see
      --  Goroutine_List). Null otherwise. A goroutine is in at most
      --  one of {a ring, a list, running, parked} at a time.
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

   --  ## Queues (ADR-0014, item 2)

   pragma Compile_Time_Error
     (Goroutine_Access'Size /= 64,
      "a ring slot holds a goroutine's address in 64 bits");

   function Item_Of is
     new Ada.Unchecked_Conversion (Goroutine_Access, Unsigned_64);
   function Goroutine_Of is
     new Ada.Unchecked_Conversion (Unsigned_64, Goroutine_Access);

   Ring_Capacity : constant := 256;
   package Rings is new Gada.Async.Run_Ring (Capacity => Ring_Capacity);

   --  A first-in, first-out list of goroutines under a short lock,
   --  linked through Goroutine_Record.Next. Count is its length,
   --  written under the lock and read without it by workers deciding
   --  whether the list is worth locking, or whether to go to sleep.
   type Goroutine_List is limited record
      Guard : Locks.Lock;
      Head  : Goroutine_Access := null;
      Tail  : Goroutine_Access := null;
      Count : aliased Unsigned_32 := 0;
   end record;

   procedure Reset (L : in out Goroutine_List);
   procedure Push (L : in out Goroutine_List; G : Goroutine_Access);
   function Pop (L : in out Goroutine_List) return Goroutine_Access;
   function Pending (L : in out Goroutine_List) return Boolean is
     (Load_4 (L.Count'Address, Seq_Cst) /= 0);

   --  The body of Pop, for a caller that holds the lock.
   function Pop_Locked (L : in out Goroutine_List) return Goroutine_Access;

   procedure Reset (L : in out Goroutine_List) is
   begin
      Locks.Reset (L.Guard);
      L.Head := null;
      L.Tail := null;
      Store_4 (L.Count'Address, 0, Seq_Cst);
   end Reset;

   procedure Push (L : in out Goroutine_List; G : Goroutine_Access) is
   begin
      Locks.Acquire (L.Guard);
      G.Next := null;
      if L.Tail = null then
         L.Head := G;
      else
         L.Tail.Next := G;
      end if;
      L.Tail := G;
      Store_4 (L.Count'Address, L.Count + 1, Seq_Cst);
      Locks.Release (L.Guard);
   end Push;

   function Pop_Locked (L : in out Goroutine_List) return Goroutine_Access is
      G : constant Goroutine_Access := L.Head;
   begin
      if G /= null then
         L.Head := G.Next;
         if L.Head = null then
            L.Tail := null;
         end if;
         G.Next := null;
         Store_4 (L.Count'Address, L.Count - 1, Seq_Cst);
      end if;
      return G;
   end Pop_Locked;

   function Pop (L : in out Goroutine_List) return Goroutine_Access is
      G : Goroutine_Access;
   begin
      if not Pending (L) then
         return null;
      end if;
      Locks.Acquire (L.Guard);
      G := Pop_Locked (L);
      Locks.Release (L.Guard);
      return G;
   end Pop;

   --  ## Processors (ADR-0014, item 2)
   --
   --  What a worker schedules from. Today each worker holds the
   --  processor of its own number for as long as it lives; the record
   --  is separate from the task so that a processor can later be
   --  handed to another thread while its worker is in a blocking
   --  call.
   --
   --  Aligned, and with the fields only the owner writes at the end,
   --  so that one processor's busy fields do not share a cache line
   --  with the next one's ring indices.
   Cache_Line : constant := 128;

   type Processor is limited record
      Ring     : Rings.Ring;
      --  Goroutines any worker may run.
      Pinned   : Goroutine_List;
      --  Goroutines pinned to this processor. Anybody pushes; only
      --  the owner pops.
      Run_Next : aliased Unsigned_64 := 0;
      --  The goroutine to run next, ahead of the ring, or 0; see
      --  "Run_Next" below. The owner fills and empties it; a thief
      --  may empty it.
      Tick     : aliased Unsigned_32 := 0;
      --  Picks made. The owner counts; it gives the global queue its
      --  turn, and a thief reads it to tell whether the processor has
      --  scheduled since it last looked.
      Streak   : Unsigned_32 := 0;
      --  Picks from Run_Next in a row. Owner only.
      Seed     : Unsigned_32 := 1;
      --  State of the generator that picks a victim. Owner only.
   end record
     with Alignment => Cache_Line;

   type Processor_Array is array (Active_Worker_Index) of Processor;
   Processors : Processor_Array;

   --  Goroutines for any processor: queued by tasks that are not
   --  workers, or overflowed from a full ring.
   Global : Goroutine_List;

   --  Which workers sleep, and how they are woken.
   Sleepers : Idle.State;

   --  Number of processors, set by Init before any worker starts.
   N_Processors : Active_Worker_Index := 1;

   --  Goroutines spawned and not yet reaped.
   In_Flight : aliased Unsigned_32 := 0;

   --  External wakers; see Add_Waker in the spec.
   N_Wakers : aliased Unsigned_32 := 0;

   --  1 from Shutdown until the workers have gone.
   Stopping : aliased Unsigned_32 := 0;

   Initialised : Boolean := False with Atomic;

   --  A worker looks at the global queue first on every
   --  Global_Period-th pick, so that a ring which never empties
   --  cannot starve it. The number is Go's.
   Global_Period : constant := 61;

   --  How many times a worker goes round the other rings before it
   --  gives up and prepares to sleep. Go's number.
   Steal_Rounds : constant := 4;

   --  ## Run_Next (ADR-0014, item 3)
   --
   --  A goroutine that wakes or spawns another usually has something
   --  for it: a value on a channel, a lock just released. Running the
   --  other one next, on the same processor, keeps that hand-off on
   --  one thread and in one cache. So Make_Ready puts the goroutine
   --  in Run_Next, which is picked ahead of the ring, and moves the
   --  previous occupant to the ring's tail.
   --
   --  Two bounds keep this from starving anybody:
   --
   --    * After Next_Streak picks from Run_Next in a row, the ring's
   --      head goes first. Two goroutines handing a turn back and
   --      forth would otherwise keep the slot full and the ring
   --      waiting for ever. (Go has no such bound; golang/go#73964.)
   --    * The global queue's turn on every Global_Period-th pick
   --      counts picks from Run_Next like any other.
   --
   --  A thief takes from Run_Next last, and only when the processor
   --  has not scheduled between two looks a moment apart: then its
   --  worker is busy in one goroutine and the occupant is waiting. A
   --  processor in the middle of a hand-off schedules every few
   --  hundred nanoseconds, and its Run_Next is left alone.
   Next_Streak : constant := 3;

   procedure Thread_Yield
     with Import, Convention => C, External_Name => "sched_yield";

   --  Workers alive, for Shutdown to wait on and for Live_Workers.
   --  Everything else that used to be under this lock is in the
   --  queues above.
   protected Lifecycle is
      procedure Worker_Started;
      procedure Worker_Stopped;

      --  Blocks until every worker has exited.
      entry Drain;

      function Live_Workers return Natural;
   private
      Workers_Active : Natural := 0;
   end Lifecycle;

   protected body Lifecycle is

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

      function Live_Workers return Natural is (Workers_Active);

   end Lifecycle;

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
   --  Each Worker_Task carries the number of its processor as a
   --  discriminant.

   task type Worker_Task (Idx : Active_Worker_Index);

   --  Test seam; see Set_Parking_Hook in the spec.
   The_Parking_Hook : Parking_Hook := null;
   pragma Atomic (The_Parking_Hook);

   procedure Set_Parking_Hook (Hook : Parking_Hook) is
   begin
      The_Parking_Hook := Hook;
   end Set_Parking_Hook;

   --  The processor the caller is running on: that of the goroutine
   --  it is, or Unbound for a task that is not a worker. (A worker on
   --  its own stack knows its number and does not ask.)
   function Here return Worker_Index;

   function Here return Worker_Index is
      G : constant Goroutine_Access := Current_Goroutine;
   begin
      return (if G = null then Unbound else G.Last_Worker);
   end Here;

   --  Put G, if there is one, at the tail of the ring of processor
   --  Idx, or in the global queue when the ring is full. For the
   --  thread that runs that processor.
   procedure Queue_Behind (Idx : Active_Worker_Index; G : Goroutine_Access);

   procedure Queue_Behind (Idx : Active_Worker_Index; G : Goroutine_Access)
   is
   begin
      if G /= null
        and then not Rings.Put (Processors (Idx).Ring, Item_Of (G))
      then
         Push (Global, G);
      end if;
   end Queue_Behind;

   --  Queue a goroutine that is off every queue and whose context is
   --  complete. From is the processor the caller runs on, or Unbound;
   --  see "Where a runnable goroutine goes" in the file header.
   procedure Make_Ready (G : Goroutine_Access; From : Worker_Index);

   procedure Make_Ready (G : Goroutine_Access; From : Worker_Index) is
      Pin : constant Worker_Index := G.Pinned_To;
   begin
      G.State := READY;
      if Pin /= Unbound then
         Push (Processors (Pin).Pinned, G);
         Idle.Wake (Sleepers, Idle.Worker_Id (Pin));
      elsif From = Unbound then
         Push (Global, G);
         Idle.Wake_One (Sleepers);
      else
         --  Run next on the caller's processor; whoever was to run
         --  next goes to the back of the ring instead.
         Queue_Behind
           (From,
            Goroutine_Of
              (Exchange_8
                 (Processors (From).Run_Next'Address, Item_Of (G),
                  Seq_Cst)));
         Idle.Wake_One (Sleepers);
      end if;
   end Make_Ready;

   --  ## Finding a goroutine to run

   --  True when Shutdown has been called and no goroutine is left.
   function Finished return Boolean is
     (Load_4 (Stopping'Address, Seq_Cst) = 1
      and then Load_4 (In_Flight'Address, Seq_Cst) = 0);

   --  One goroutine from the global queue to run now, and a share of
   --  the rest moved to the caller's ring so that the next picks need
   --  no lock. Called with that ring empty.
   function Take_Global (Idx : Active_Worker_Index) return Goroutine_Access;

   function Take_Global (Idx : Active_Worker_Index) return Goroutine_Access
   is
      First  : Goroutine_Access;
      More   : Goroutine_Access;
      Share  : Unsigned_32;
      Queued : Boolean;
   begin
      if not Pending (Global) then
         return null;
      end if;
      Locks.Acquire (Global.Guard);
      First := Pop_Locked (Global);
      --  An equal share for each processor, and no more than half a
      --  ring: the rest of the ring is for what this goroutine and
      --  its successors make runnable.
      Share := Unsigned_32'Min
        (Global.Count / Unsigned_32 (N_Processors), Ring_Capacity / 2);
      for I in 1 .. Share loop
         More := Pop_Locked (Global);
         Queued := Rings.Put (Processors (Idx).Ring, Item_Of (More));
         pragma Assert (Queued);
      end loop;
      Locks.Release (Global.Guard);
      return First;
   end Take_Global;

   --  The occupant of P's Run_Next, if P has not scheduled between
   --  two looks with a pause between them; null otherwise. For a
   --  thief; see "Run_Next".
   function Take_Stuck_Next (P : in out Processor) return Goroutine_Access;

   function Take_Stuck_Next (P : in out Processor) return Goroutine_Access is
      Before : constant Unsigned_32 := Load_4 (P.Tick'Address, Acquire);
      Seen   : aliased Unsigned_64 := Load_8 (P.Run_Next'Address, Acquire);
      Taken  : Boolean := False;
   begin
      if Seen /= 0 then
         Thread_Yield;
         --  The same occupant after the pause could be a new turn of
         --  the same goroutine; the tick settles that.
         Taken := Load_4 (P.Tick'Address, Acquire) = Before
           and then Compare_Exchange_8
             (P.Run_Next'Address, Seen'Address, 0, False, Seq_Cst, Seq_Cst);
      end if;
      return (if Taken then Goroutine_Of (Seen) else null);
   end Take_Stuck_Next;

   --  Half of some other processor's ring: one goroutine to run now,
   --  the others into the caller's ring. Null when every ring was
   --  empty on each of Steal_Rounds passes.
   function Steal (Idx : Active_Worker_Index) return Goroutine_Access;

   function Steal (Idx : Active_Worker_Index) return Goroutine_Access is
      Me     : Processor renames Processors (Idx);
      N      : constant Unsigned_32 := Unsigned_32 (N_Processors);
      Victim : Active_Worker_Index;
      G      : Goroutine_Access;
   begin
      for Round in 1 .. Steal_Rounds loop
         --  Start somewhere else each time, so that the workers do
         --  not all fall on the same victim (xorshift, Marsaglia).
         Me.Seed := Me.Seed xor Shift_Left (Me.Seed, 13);
         Me.Seed := Me.Seed xor Shift_Right (Me.Seed, 17);
         Me.Seed := Me.Seed xor Shift_Left (Me.Seed, 5);
         for K in 0 .. N - 1 loop
            Victim := Active_Worker_Index ((Me.Seed + K) mod N + 1);
            if Victim /= Idx then
               G := Goroutine_Of
                 (Rings.Grab (Processors (Victim).Ring, Me.Ring));
               if G /= null then
                  return G;
               end if;
            end if;
         end loop;
      end loop;
      --  Nothing in any ring. Is some processor stuck in one
      --  goroutine with another waiting in its Run_Next?
      for K in 0 .. N - 1 loop
         Victim := Active_Worker_Index ((Me.Seed + K) mod N + 1);
         if Victim /= Idx then
            G := Take_Stuck_Next (Processors (Victim));
            if G /= null then
               return G;
            end if;
         end if;
      end loop;
      return null;
   end Steal;

   --  Is there anything a worker about to sleep should stay up for?
   function Work_Waits (Idx : Active_Worker_Index) return Boolean;

   --  No early return: which queue has work first is a matter of
   --  timing, and no line here should run only in a lucky test run.
   function Work_Waits (Idx : Active_Worker_Index) return Boolean is
      Found : Boolean :=
        Pending (Processors (Idx).Pinned) or else Pending (Global);
   begin
      for P in 1 .. N_Processors loop
         Found := Found
           or else not Rings.Is_Empty (Processors (P).Ring)
           or else Load_8 (Processors (P).Run_Next'Address, Seq_Cst) /= 0;
      end loop;
      return Found;
   end Work_Waits;

   --  The owner's pick from its own Run_Next, counted in Streak.
   function Take_Next (Me : in out Processor) return Goroutine_Access;

   function Take_Next (Me : in out Processor) return Goroutine_Access is
      G : Goroutine_Access := null;
   begin
      --  Only this thread fills the slot, so a look before the
      --  exchange saves the write when it is empty.
      if Load_8 (Me.Run_Next'Address, Relaxed) /= 0 then
         G := Goroutine_Of (Exchange_8 (Me.Run_Next'Address, 0, Seq_Cst));
         Me.Streak := Me.Streak + 1;
      end if;
      return G;
   end Take_Next;

   --  The next goroutine for the worker of processor Idx, sleeping
   --  until there is one. Null when the scheduler has finished.
   --
   --  The sleeping and waking follow the loop in the spec of
   --  Gada.Async.Idle; keep the two in step.
   function Find_Runnable (Idx : Active_Worker_Index) return Goroutine_Access;

   function Find_Runnable (Idx : Active_Worker_Index) return Goroutine_Access
   is
      Me        : Processor renames Processors (Idx);
      Self      : constant Idle.Worker_Id := Idle.Worker_Id (Idx);
      Searching : Boolean := False;
      G         : Goroutine_Access := null;
   begin
      loop
         Store_4 (Me.Tick'Address, Me.Tick + 1, Release);
         if Me.Tick mod Global_Period = 0 then
            G := Pop (Global);
         end if;
         if G = null then
            G := Pop (Me.Pinned);
         end if;
         if G = null and then Me.Streak < Next_Streak then
            G := Take_Next (Me);
         end if;
         if G = null then
            G := Goroutine_Of (Rings.Get (Me.Ring));
            Me.Streak := 0;
         end if;
         if G = null then
            --  The ring had its chance and was empty.
            G := Take_Next (Me);
         end if;
         if G = null then
            G := Take_Global (Idx);
         end if;
         exit when G /= null or else Finished;

         if N_Processors > 1
           and then (Searching or else Idle.Try_Search (Sleepers))
         then
            Searching := True;
            G := Steal (Idx);
            exit when G /= null;
         end if;

         Idle.Prepare_Sleep (Sleepers, Self, Searching);
         Searching := Idle.Sleep_Unless
           (Sleepers, Self,
            Stay       => Work_Waits (Idx) or else Finished,
            Timeout_Ns => Futex.Forever);
      end loop;
      if Searching and then Idle.Found_Work (Sleepers) then
         Idle.Wake_One (Sleepers);
      end if;
      return G;
   end Find_Runnable;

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

      Me     : Processor renames Processors (Idx);
      G      : Goroutine_Access;
      Unused : Unsigned_32;
   begin
      loop
         G := Find_Runnable (Idx);
         exit when G = null;

         G.Last_Worker := Idx;
         G.Worker_Ctx := Gada.Async.Context.Active;
         Set_Current_Goroutine (G);

         G.State := RUNNING;
         Gada.Async.Context.Switch_To (G.Ctx);

         Set_Current_Goroutine (null);

         case G.State is
            when YIELDED =>
               --  Back of the queue: the tail of this processor's
               --  ring, with no lock. A pinned goroutine must not be
               --  where another worker can take it.
               G.State := READY;
               if G.Pinned_To /= Unbound then
                  Push (Me.Pinned, G);
               elsif not Rings.Put (Me.Ring, Item_Of (G)) then
                  Push (Global, G);
                  Idle.Wake_One (Sleepers);
               end if;
            when PARKED =>
               --  The switch is complete, so the park can be
               --  committed (see "Parking"). After a successful
               --  commit another worker may already be running G:
               --  it must not be touched again here.
               declare
                  Hook : constant Parking_Hook := The_Parking_Hook;
               begin
                  if Hook /= null then
                     Hook.all;
                  end if;
                  if not Park_Word.Commit_Park (G.Parking) then
                     --  An Unpark came while G was switching out.
                     Make_Ready (G, Idx);
                  end if;
               end;
            when DONE =>
               Free_Local_Storage (G);
               Gada.Async.Context.Free (G.Ctx);
               Free_Goroutine (G);
               if Fetch_Sub_4 (In_Flight'Address, 1, Seq_Cst) = 1
                 and then Load_4 (Stopping'Address, Seq_Cst) = 1
               then
                  --  That was the last goroutine and Shutdown is
                  --  waiting: let the sleeping workers see it.
                  Idle.Wake_All (Sleepers);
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
      Lifecycle.Worker_Stopped;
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

   function Is_Running return Boolean is (Initialised);

   procedure Init (Workers : Natural := 0) is
      Effective_Workers : constant Active_Worker_Index :=
        (if Workers = 0
         then Active_Worker_Index (Default_Workers)
         else Active_Worker_Index (Workers));
   begin
      if Initialised then
         raise Program_Error
           with "Gada.Async.Scheduler.Init called twice without Shutdown";
      end if;
      --  The collector must be initialised, with thread registration
      --  enabled, before the first worker registers (and from the main
      --  thread, which this is); see Collector_Registration.
      Gada.Core.Memory.Initialize;
      --  Everything the workers share, before the first one starts. A
      --  goroutine left parked by an earlier run is forgotten here:
      --  nothing can wake it once its scheduler has shut down.
      N_Processors := Effective_Workers;
      Store_4 (In_Flight'Address, 0, Seq_Cst);
      Store_4 (Stopping'Address, 0, Seq_Cst);
      Reset (Global);
      Idle.Reset (Sleepers, Idle.Worker_Id (Effective_Workers));
      for I in 1 .. Effective_Workers loop
         Rings.Reset (Processors (I).Ring);
         Reset (Processors (I).Pinned);
         Store_8 (Processors (I).Run_Next'Address, 0, Seq_Cst);
         Store_4 (Processors (I).Tick'Address, 0, Seq_Cst);
         Processors (I).Streak := 0;
         Processors (I).Seed := Unsigned_32 (I) * 16#9E37_79B9#;
      end loop;
      Initialised := True;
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
            Lifecycle.Worker_Started;
            The_Workers (I) := new Worker_Task (Idx => I);
         end loop;
      exception
         --  LCOV_EXCL_START — rollback when `new Worker_Task` fails;
         --  see runtime/COVERAGE.md (gada-async-scheduler, Init).
         when others =>
            Lifecycle.Worker_Stopped;
            Store_4 (Stopping'Address, 1, Seq_Cst);
            Idle.Wake_All (Sleepers);
            Lifecycle.Drain;
            The_Workers := null;
            Initialised := False;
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
      G      : Goroutine_Access;
      Unused : Unsigned_32;
   begin
      --  Check Init before allocating: the record's pool initialises the
      --  collector, which must not happen on a task that may end. Make
      --  failing below would leak the record, so it is freed there
      --  before re-raising.
      if not Initialised then
         raise Program_Error
           with "Gada.Async.Scheduler.Spawn called before Init";
      end if;
      G := new Goroutine_Record;
      Park_Word.Reset (G.Parking);
      G.Body_Proc     := Body_Proc;
      G.Spawn_Closure := Closure;
      G.State         := READY;
      begin
         --  256 KB: empirically large enough for nested protected
         --  operations called from inside a goroutine body — Send
         --  on a buffered channel is a protected action that calls
         --  Unpark, and GNAT's protected-cleanup-handler frames add
         --  up. The 64 KB default from Gada.Async.Context.Make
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
      Unused := Fetch_Add_4 (In_Flight'Address, 1, Seq_Cst);
      Make_Ready (G, Here);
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
      G : constant Goroutine_Access := Current_Goroutine;
   begin
      if G = null then
         --  Called from a non-goroutine context. Documented no-op so
         --  generated code can call Park unconditionally.
         return;
      end if;
      if not Park_Word.Begin_Park (G.Parking) then
         --  The Unpark this Park would wait for has already happened.
         return;
      end if;
      G.State := PARKED;
      Gada.Async.Context.Switch_To (G.Worker_Ctx);
      --  Resumed, possibly on another worker's thread: whoever woke us
      --  queued us, a worker popped us, stamped State => RUNNING and
      --  switched in. Nothing read from the thread before the switch
      --  may be used from here on.
   end Park;

   procedure Unpark (G : Goroutine_Id) is
   begin
      if G.Ref = null then
         --  No_Goroutine handle; documented no-op.
         return;
      end if;
      if Park_Word.Unpark (G.Ref.Parking) then
         Make_Ready (G.Ref, Here);
      end if;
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
      if not Initialised then
         return;  --  idempotent half-init / half-teardown
      end if;
      --  Workers leave once no goroutine is left (Finished). The ones
      --  asleep have to be told to look.
      Store_4 (Stopping'Address, 1, Seq_Cst);
      Idle.Wake_All (Sleepers);
      Lifecycle.Drain;
      Initialised := False;
      The_Workers := null;
   end Shutdown;

   function Live_Goroutines return Natural is
   begin
      return Natural (Load_4 (In_Flight'Address, Seq_Cst));
   end Live_Goroutines;

   function Live_Workers return Natural is
   begin
      return Lifecycle.Live_Workers;
   end Live_Workers;

   --  Written only by the generated main's prologue / tests.
   Detect_Deadlock : Boolean := False;
   pragma Atomic (Detect_Deadlock);

   procedure Set_Deadlock_Detection (On : Boolean) is
   begin
      Detect_Deadlock := On;
   end Set_Deadlock_Detection;

   procedure Add_Waker is
      Unused : Unsigned_32;
   begin
      Unused := Fetch_Add_4 (N_Wakers'Address, 1, Seq_Cst);
   end Add_Waker;

   procedure Remove_Waker is
      Unused : Unsigned_32;
   begin
      Unused := Fetch_Sub_4 (N_Wakers'Address, 1, Seq_Cst);
   end Remove_Waker;

   function Pending_Wakers return Natural is
     (Natural (Load_4 (N_Wakers'Address, Seq_Cst)));

   --  The two counts are read one after the other, not together. A
   --  caller must not act on one True: Main_Block asks twice with a
   --  poll between, which is what the spec requires.
   function No_Progress_Possible return Boolean is
     (Detect_Deadlock
      and then Load_4 (In_Flight'Address, Seq_Cst) = 0
      and then Load_4 (N_Wakers'Address, Seq_Cst) = 0);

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
