--  Body of Scheduler_Suite — see spec for property list.
--
--  Globals (Counter, Done_Yields) are package-level rather than
--  test-procedure locals because the goroutine bodies passed to Spawn
--  are parameterless `access procedure` values: there is no closure
--  mechanism to thread per-test state through, so the bodies must
--  reach through file-scope state. Each test resets the globals it
--  reads before driving Spawn — order-of-registration is not
--  contractual under AUnit, defensive resets keep failures localised.
--
--  Worker count: every test except Test_Pool_Distributes_Across_Workers
--  passes Init (Workers => 1) explicitly. The shared Counter / Yields_Run
--  globals would otherwise race under the multi-worker default
--  (Number_Of_CPUs ≥ 2 on every CI runner), and the existing tests are
--  about scheduler-control properties (yields re-schedule, body runs
--  exactly once, etc.), not about multi-worker distribution.
--  Test_Pool_Distributes_Across_Workers drives Workers => 2 explicitly
--  and observes the distribution through a protected `Worker_Recorder`
--  rather than racy shared counters.
pragma Warnings (Off, "use of an anonymous access type allocator");

with Ada.Real_Time;
with Ada.Synchronous_Task_Control;
with Ada.Task_Identification;
with Ada.Text_IO;
with Ada.Unchecked_Conversion;
with Ada.Unchecked_Deallocation;
with Ada.Exceptions;
with AUnit.Assertions; use AUnit.Assertions;

with Gada.Async.Scheduler; use Gada.Async.Scheduler;
with Gada.Core.Memory;
with Gada.Core.Memory.Pools;
with Gc_Root_Helpers; use Gc_Root_Helpers;
with Gada.Core.Panic;
with Gada.Core.Process;
with System; use type System.Address;
with System.Address_To_Access_Conversions;
with System.Atomic_Operations.Integer_Arithmetic;
with System.Storage_Elements;

package body Scheduler_Suite is

   --  Counter is bumped by Increment_Once from every worker of a
   --  multi-worker Init, so the bump must be atomic: a plain
   --  `Counter := @ + 1` loses an increment when two workers run it
   --  at once. That lost update left Test_Syscall_Doesnt_Stall_
   --  Siblings at 49 of 50, and because its assertion fired before
   --  Exit_Syscall, the parked goroutine was never woken and the next
   --  test's Shutdown waited for it forever — the intermittent
   --  "hangs after the ping-pong benchmark" suite hang
   --  (docs/imperfections.md, Resolved).
   type Atomic_Count is new Integer with Atomic;
   package Count_Ops is
     new System.Atomic_Operations.Integer_Arithmetic (Atomic_Count);
   Counter        : aliased Atomic_Count := 0;
   Yield_Iterations : constant := 100;
   Yields_Run     : Natural := 0;
   Yield_Done     : Boolean := False;

   procedure Increment_Once;
   procedure Increment_Many;
   procedure Yield_Then_Mark;
   procedure Record_Current_Worker;
   procedure Park_Body;
   procedure Self_Test_Unpark_Of_Never_Run;
   procedure Syscall_Body;
   procedure Body_That_Raises;
   procedure Body_That_Panics;
   procedure Token_Probe_Body;
   procedure Panic_Isolation_Body;
   procedure Closure_Worker;
   procedure Spinner_Body;
   procedure Park_Then_Release_Body;
   procedure Release_Body;

   --  ## Yield-loop fairness (Test_Yield_Loop_Runs_Unparked_Goroutine
   --  and Test_Yield_Loop_Runs_Fresh_Spawn)
   --
   --  Spinner_Body yield-loops until another goroutine sets
   --  Spin_Release — the shape of a select-polling receiver waiting
   --  for a sender. On one worker the release must come from a
   --  goroutine that is NOT in the worker's Local list: one Unpark'd
   --  into its ring, or one freshly spawned into the global queue. The spinner
   --  gives up after Spin_Limit (and records it) so a starving
   --  scheduler fails the test instead of hanging the suite.
   Spin_Limit       : constant Ada.Real_Time.Time_Span :=
     Ada.Real_Time.Seconds (2);
   Spin_Release     : Boolean := False with Atomic;
   Spin_Started     : Boolean := False with Atomic;
   Spin_Gave_Up     : Boolean := False with Atomic;
   Spin_Done        : Boolean := False with Atomic;
   Parker_Reached   : Boolean := False with Atomic;
   The_Parker       : Goroutine_Id := No_Goroutine;

   procedure Spinner_Body is
      use type Ada.Real_Time.Time;
      Deadline : constant Ada.Real_Time.Time :=
        Ada.Real_Time.Clock + Spin_Limit;
   begin
      Spin_Started := True;
      while not Spin_Release loop
         if Ada.Real_Time.Clock > Deadline then
            Spin_Gave_Up := True;
            exit;
         end if;
         Gada.Async.Scheduler.Yield;
      end loop;
      Spin_Done := True;
   end Spinner_Body;

   procedure Park_Then_Release_Body is
   begin
      Parker_Reached := True;
      Gada.Async.Scheduler.Park;
      Spin_Release := True;
   end Park_Then_Release_Body;

   procedure Release_Body is
   begin
      Spin_Release := True;
   end Release_Body;

   --  ## Collector roots
   --
   --  Every test here collects while the object under test is reachable
   --  only from the place under test, records what it observed, and
   --  asserts only after every goroutine it started has been released
   --  and Shutdown has joined it — an assertion that fires while a
   --  goroutine is still parked leaves it parked and hangs the next
   --  Shutdown (docs/imperfections.md, Resolved: suite hang).

   --  Hold_And_Park keeps cells only on its goroutine stack and parks.
   --  Witness_Parked runs after it on the same single worker, so by the
   --  time it has run the holder is parked, not merely about to.
   Holder_Refs   : Ref_Array;
   Holder_Ready  : Boolean := False with Atomic;
   Holder_Parked : Boolean := False with Atomic;
   Holder_Intact : Natural := 0 with Atomic;

   procedure Hold_And_Park;
   procedure Hold_And_Park is
      Cells : Addr_Array;
   begin
      Fill (Cells, Holder_Refs);
      Holder_Ready := True;
      Gada.Async.Scheduler.Park;
      Holder_Intact := Intact_Count (Cells);
   end Hold_And_Park;

   procedure Witness_Parked;
   procedure Witness_Parked is
   begin
      Holder_Parked := True;
   end Witness_Parked;

   --  Blocker_Body occupies the only worker (no yield) until released,
   --  so a goroutine spawned meanwhile stays queued, not started. It
   --  gives up after Spin_Limit so a broken test cannot hang the suite.
   Blocker_Running : Boolean := False with Atomic;
   Blocker_Release : Boolean := False with Atomic;

   procedure Blocker_Body;
   procedure Blocker_Body is
      use type Ada.Real_Time.Time;
      Deadline : constant Ada.Real_Time.Time :=
        Ada.Real_Time.Clock + Spin_Limit;
   begin
      Blocker_Running := True;
      while not Blocker_Release and then Ada.Real_Time.Clock < Deadline
      loop
         null;
      end loop;
   end Blocker_Body;

   --  The shape of a compiler-emitted `go f(a, b)` argument record:
   --  allocated at the spawn site from the scanned pool, read and freed
   --  by the goroutine when it starts.
   type Payload is record
      Cells : Addr_Array;
   end record;
   type Payload_Access is access Payload
     with Storage_Pool => Gada.Core.Memory.Pools.Scanned;
   procedure Free_Payload is
     new Ada.Unchecked_Deallocation (Payload, Payload_Access);
   function Payload_Address is
     new Ada.Unchecked_Conversion (Payload_Access, System.Address);
   function Payload_Of is
     new Ada.Unchecked_Conversion (System.Address, Payload_Access);

   Payload_Refs   : Ref_Array;
   Payload_Ran    : Boolean := False with Atomic;
   Payload_Intact : Natural := 0 with Atomic;

   procedure Payload_Body;
   procedure Payload_Body is
      P : Payload_Access := Payload_Of (Closure (Current));
   begin
      Payload_Intact := Intact_Count (P.Cells);
      Free_Payload (P);
      Payload_Ran := True;
   end Payload_Body;

   --  Build the payload in its own frame, so the spawning stack keeps
   --  no copy of the cell addresses once it returns.
   function Spawn_Payload return Goroutine_Id;
   function Spawn_Payload return Goroutine_Id is
      P : constant Payload_Access := new Payload;
   begin
      Fill (P.Cells, Payload_Refs);
      return Spawn (Payload_Body'Access, Payload_Address (P));
   end Spawn_Payload;

   --  Cells held only by unconstrained function results, which GNAT keeps
   --  on the secondary stack: one list in its first chunk, one in a chunk
   --  it adds from the heap. Checked after a collection by another
   --  goroutine (this one parked) and after its own (running).
   Sec_Small : Ref_List (1 .. Small_List);
   Sec_Big   : Ref_List (1 .. Big_List);

   Sec_Lost_Parked  : Natural := Natural'Last with Atomic;
   Sec_Lost_Running : Natural := Natural'Last with Atomic;
   Sec_Intact       : Natural := 0 with Atomic;

   function Sec_Lost return Natural is
     (Collected_Count (Sec_Small) + Collected_Count (Sec_Big));

   procedure Sec_Holder_Body;
   procedure Sec_Holder_Body is
      Small : constant Addr_List := Secondary_Cells (Sec_Small);
      Big   : constant Addr_List := Secondary_Cells (Sec_Big);
   begin
      Gada.Async.Scheduler.Yield;  --  Sec_Collector_Body runs
      Sec_Lost_Parked := Sec_Lost;
      Gada.Core.Memory.Collect;
      Sec_Lost_Running := Sec_Lost;
      Sec_Intact := Intact_Count (Small) + Intact_Count (Big);
   end Sec_Holder_Body;

   procedure Sec_Collector_Body;
   procedure Sec_Collector_Body is
   begin
      Gada.Core.Memory.Collect;
   end Sec_Collector_Body;

   --  Goroutines interleaving on one worker while String temporaries are
   --  live (a concatenation whose operands yield).
   Text_Goroutines : constant := 20;

   Text_Seq  : aliased Atomic_Count := 0;
   Text_Done : aliased Atomic_Count := 0;
   Text_Bad  : aliased Atomic_Count := 0;

   function Slow_Text (C : Character; N : Positive) return String;
   function Slow_Text (C : Character; N : Positive) return String is
   begin
      Gada.Async.Scheduler.Yield;
      return [1 .. N => C];
   end Slow_Text;

   procedure Text_Body;
   procedure Text_Body is
      Id     : constant Natural :=
        Natural (Count_Ops.Atomic_Fetch_And_Add (Text_Seq, 1));
      Len    : constant Positive := 50 * (Id + 1);
      A      : constant Character := Character'Val (65 + Id);
      Wanted : constant String (1 .. 2 * Len) :=
        String'([1 .. Len => A]) & String'([1 .. Len => 'z']);
   begin
      for Round in 1 .. 50 loop
         if Slow_Text (A, Len) & Slow_Text ('z', Len) /= Wanted then
            Count_Ops.Atomic_Add (Text_Bad, 1);
         end if;
      end loop;
      Count_Ops.Atomic_Add (Text_Done, 1);
   exception
      --  A corrupted secondary stack can also raise.
      when others =>
         Count_Ops.Atomic_Add (Text_Bad, 1);
   end Text_Body;

   --  A goroutine that stays alive until Spawned_Release, or Spin_Limit.
   Spawned_Release : Boolean := False with Atomic;

   procedure Spawned_Body;
   procedure Spawned_Body is
      use type Ada.Real_Time.Time;
      Deadline : constant Ada.Real_Time.Time :=
        Ada.Real_Time.Clock + Spin_Limit;
   begin
      while not Spawned_Release and then Ada.Real_Time.Clock < Deadline loop
         Gada.Async.Scheduler.Yield;
      end loop;
   end Spawned_Body;

   --  Stress: each goroutine builds a linked list of collected nodes
   --  held only by its own stack, yielding (so its stack is parked) and
   --  collecting (on a goroutine stack, from a worker thread) as it
   --  goes, while the main task collects in a loop; then it walks the
   --  list and counts every node that is not what it stored.
   Stress_Goroutines : constant := 32;
   Stress_Nodes      : constant := 2_000;

   type Node is record
      Next  : System.Address;
      Value : Integer;
   end record;
   package Nodes is new System.Address_To_Access_Conversions (Node);

   Stress_Seq  : aliased Atomic_Count := 0;
   Stress_Done : aliased Atomic_Count := 0;
   Stress_Bad  : aliased Atomic_Count := 0;

   procedure Stress_Body;
   procedure Stress_Body is
      Id       : constant Integer :=
        Integer (Count_Ops.Atomic_Fetch_And_Add (Stress_Seq, 1));
      Head     : System.Address := System.Null_Address;
      Cur      : System.Address;
      Expected : Integer := Stress_Nodes;
      Garbage  : System.Address;
      pragma Unreferenced (Garbage);
   begin
      for I in 1 .. Stress_Nodes loop
         Cur := Gada.Core.Memory.Allocate (Node'Max_Size_In_Storage_Elements);
         Nodes.To_Pointer (Cur).all :=
           (Next => Head, Value => Id * 100_000 + I);
         Head := Cur;
         --  Unreachable churn, so the heap fills and libgc also
         --  collects on its own, at allocation points.
         Garbage := Gada.Core.Memory.Allocate (256);
         if I mod 100 = 0 then
            Gada.Async.Scheduler.Yield;
         end if;
         if I mod 500 = 0 then
            Gada.Core.Memory.Collect;
         end if;
      end loop;
      Cur := Head;
      while Cur /= System.Null_Address loop
         if Nodes.To_Pointer (Cur).Value /= Id * 100_000 + Expected then
            Count_Ops.Atomic_Add (Stress_Bad, 1);
         end if;
         Expected := Expected - 1;
         Cur := Nodes.To_Pointer (Cur).Next;
         if Expected mod 100 = 0 then
            Gada.Async.Scheduler.Yield;
         end if;
      end loop;
      if Expected /= 0 then
         Count_Ops.Atomic_Add (Stress_Bad, 1);
      end if;
      Count_Ops.Atomic_Add (Stress_Done, 1);
   end Stress_Body;

   procedure Increment_Once is
   begin
      Count_Ops.Atomic_Add (Counter, 1);
   end Increment_Once;

   --  Bumps_Per_Body back-to-back Increment_Once calls: run on several
   --  workers at once, these collide often enough that a non-atomic
   --  Increment_Once loses updates on practically every run.
   Bumps_Per_Body : constant := 10_000;
   procedure Increment_Many is
   begin
      for Bump in 1 .. Bumps_Per_Body loop
         Increment_Once;
      end loop;
   end Increment_Many;

   procedure Yield_Then_Mark is
   begin
      for Iteration in 1 .. Yield_Iterations loop
         Yields_Run := @ + 1;
         Gada.Async.Scheduler.Yield;
      end loop;
      Yield_Done := True;
   end Yield_Then_Mark;

   --  ## Multi-worker observation surface
   --
   --  Worker_Recorder is a protected object the multi-worker test uses
   --  to observe which worker tasks actually ran goroutines. Each
   --  goroutine body calls Note (Current_Task) — Ada's Current_Task
   --  lookup goes through the OS thread, which under our goroutine-
   --  pinning rule is the same as the worker that picked up the
   --  goroutine. Distinct_Count then deduplicates the recorded
   --  Task_Ids; the test asserts >= 2.
   --
   --  Protected for thread-safety because N goroutines on N workers
   --  call Note concurrently. Distinct_Count is a function (read-
   --  only) but goes through the same lock for memory ordering.
   --  ("Note" rather than "Record" because the latter is an Ada
   --  reserved word.)
   Max_Recorded : constant := 256;
   type Tid_Slots is
     array (1 .. Max_Recorded) of Ada.Task_Identification.Task_Id;

   protected Worker_Recorder is
      procedure Note (Tid : Ada.Task_Identification.Task_Id);
      function  Distinct_Count return Natural;
      procedure Reset;
   private
      Tids : Tid_Slots := [others => Ada.Task_Identification.Null_Task_Id];
      Len  : Natural   := 0;
   end Worker_Recorder;

   protected body Worker_Recorder is

      procedure Note (Tid : Ada.Task_Identification.Task_Id) is
      begin
         if Len < Max_Recorded then
            Len := @ + 1;
            Tids (Len) := Tid;
         end if;
      end Note;

      function Distinct_Count return Natural is
         use type Ada.Task_Identification.Task_Id;
         Count : Natural := 0;
      begin
         for I in 1 .. Len loop
            declare
               Already_Seen : Boolean := False;
            begin
               for J in 1 .. I - 1 loop
                  if Tids (J) = Tids (I) then
                     Already_Seen := True;
                     exit;
                  end if;
               end loop;
               if not Already_Seen then
                  Count := @ + 1;
               end if;
            end;
         end loop;
         return Count;
      end Distinct_Count;

      procedure Reset is
      begin
         Len := 0;
         Tids := [others => Ada.Task_Identification.Null_Task_Id];
      end Reset;

   end Worker_Recorder;

   --  Notes its worker, then occupies it (no yield) until another one is noted
   --  or Record_Deadline passes: otherwise one fast worker can run
   --  every goroutine while a loaded host keeps the other from starting.
   Record_Deadline : Ada.Real_Time.Time := Ada.Real_Time.Time_First;

   procedure Record_Current_Worker is
      use type Ada.Real_Time.Time;
   begin
      Worker_Recorder.Note (Ada.Task_Identification.Current_Task);
      while Worker_Recorder.Distinct_Count < 2
        and then Ada.Real_Time.Clock < Record_Deadline
      loop
         delay 0.001;
      end loop;
   end Record_Current_Worker;

   --  ## Per-goroutine panic-storage observation surface
   --
   --  Int_Panic is the per-program panic instantiation (Integer
   --  payload, Default = 0). Phase 3 promotes Gada.Core.Panic's
   --  pending stack from a process-global to per-goroutine storage
   --  reached through the scheduler's opaque Local_Storage slot;
   --  Panic_Isolation_Body is the test that the promotion actually
   --  isolates concurrent panickers.
   --
   --  Each goroutine: dispense a unique Id, Do_Panic (Id) into its own
   --  state, Yield (so siblings on the same worker push their own Ids
   --  in between), then Recover and assert it got *its own* Id back. A
   --  process-global stack — or a pragma Thread_Local_Storage slot
   --  shared by every goroutine multiplexed onto one worker — would
   --  hand back a sibling's value here; per-goroutine storage cannot.
   --  Bodies are parameterless `access procedure` (no closure), so the
   --  Id is dispensed from the protected Panic_Ledger at body entry.
   Panic_Goroutines : constant := 100;
   type Result_Flags is array (1 .. Panic_Goroutines) of Boolean;

   function Int_Image (V : Integer) return String is (V'Image);
   function Int_Of_Text (Text : String) return Integer is (Text'Length);

   package Int_Panic is new Gada.Core.Panic
     (Payload_Type       => Integer,
      Default            => 0,
      Image              => Int_Image,
      From_Runtime_Error => Int_Of_Text);

   protected Panic_Ledger is
      procedure Reset;
      procedure Next_Id (Id : out Positive);
      procedure Mark (Id : Positive; Isolated : Boolean);
      function  Marked return Natural;
      function  All_Isolated return Boolean;
   private
      Dispensed : Natural := 0;
      Marks     : Natural := 0;
      Results   : Result_Flags := [others => False];
   end Panic_Ledger;

   protected body Panic_Ledger is

      procedure Reset is
      begin
         Dispensed := 0;
         Marks     := 0;
         Results   := [others => False];
      end Reset;

      procedure Next_Id (Id : out Positive) is
      begin
         Dispensed := @ + 1;
         Id        := Dispensed;
      end Next_Id;

      procedure Mark (Id : Positive; Isolated : Boolean) is
      begin
         Results (Id) := Isolated;
         Marks        := @ + 1;
      end Mark;

      function Marked return Natural is (Marks);

      function All_Isolated return Boolean is
        (for all R of Results => R);

   end Panic_Ledger;

   procedure Panic_Isolation_Body is
      My_Id : Positive;
      Got   : Integer;
   begin
      Panic_Ledger.Next_Id (My_Id);
      --  Push My_Id onto this goroutine's own pending-panic state.
      --  Catch Panicking locally so the trampoline sees a normal
      --  return (matches compiler-emit's per-function catch-all).
      begin
         Int_Panic.Do_Panic (My_Id);
      exception
         when Int_Panic.Panicking =>
            null;
      end;
      --  Hand the worker to a sibling, which will push *its* Id.
      Gada.Async.Scheduler.Yield;
      --  Resumed: our state must still hold My_Id, untouched by the
      --  siblings that ran on this worker while we were yielded.
      Got := Int_Panic.Recover;
      Panic_Ledger.Mark (My_Id, Got = My_Id);
   end Panic_Isolation_Body;

   --  ## Spawn-closure round-trip surface
   --
   --  Mirrors, by hand, exactly what the compiler emits for `go
   --  relay(x, y)`: a per-spawn heap record carrying the argument
   --  snapshot, passed through Spawn's opaque Closure parameter and
   --  read back inside the goroutine via Closure (Current). Each of the
   --  100 spawns gets a distinct (A, B) pair with the invariant
   --  B = A * 1000; the worker asserts its own pair still satisfies the
   --  invariant (so closures did not cross-contaminate) and records the
   --  result keyed by A. Bodies are parameterless `access procedure`,
   --  so the per-spawn data travels *only* through the closure pointer —
   --  which is the property under test.
   Closure_Goroutines : constant := 100;
   type Pair_Flags is array (1 .. Closure_Goroutines) of Boolean;

   type Arg_Pair is record
      A : Integer;
      B : Integer;
   end record;
   type Arg_Pair_Access is access Arg_Pair;

   function To_Arg_Pair is
     new Ada.Unchecked_Conversion (System.Address, Arg_Pair_Access);
   function To_Address is
     new Ada.Unchecked_Conversion (Arg_Pair_Access, System.Address);
   procedure Free_Arg_Pair is
     new Ada.Unchecked_Deallocation (Arg_Pair, Arg_Pair_Access);

   protected Closure_Ledger is
      procedure Reset;
      procedure Mark (Id : Positive; Correct : Boolean);
      function  Marked return Natural;
      function  All_Correct return Boolean;
   private
      Marks   : Natural    := 0;
      Results : Pair_Flags := [others => False];
   end Closure_Ledger;

   protected body Closure_Ledger is

      procedure Reset is
      begin
         Marks   := 0;
         Results := [others => False];
      end Reset;

      procedure Mark (Id : Positive; Correct : Boolean) is
      begin
         Results (Id) := Correct;
         Marks        := @ + 1;
      end Mark;

      function Marked return Natural is (Marks);

      function All_Correct return Boolean is (for all R of Results => R);

   end Closure_Ledger;

   procedure Closure_Worker is
      C : Arg_Pair_Access :=
        To_Arg_Pair (Gada.Async.Scheduler.Closure (Current));
      A : constant Integer := C.A;
      B : constant Integer := C.B;
   begin
      --  Record snapshot is copied into A/B above; the heap block is
      --  dead now, so free it (no per-spawn leak — same shape the
      --  generated Go_Worker uses).
      Free_Arg_Pair (C);
      Closure_Ledger.Mark (A, B = A * 1000);
   end Closure_Worker;

   --  ## Park_Tracker — sequence buffer for the Park/Unpark test
   --
   --  Park_Body marks "1" before parking and "2" after Unpark resumes
   --  it. The test asserts the final sequence is "12" — proves both
   --  the Park-suspends-before-mark-2 and the Unpark-resumes paths.
   --  Protected because the goroutine writes from a worker task while
   --  the main test task reads. Buffer is a fixed-size character
   --  array indexed by an internal counter; over-size is harmless.
   protected Park_Tracker is
      procedure Mark (Stage : Character);
      function  Sequence return String;
      procedure Reset;
   private
      Buf  : String (1 .. 16) := [others => ' '];
      Last : Natural          := 0;
   end Park_Tracker;

   protected body Park_Tracker is

      procedure Mark (Stage : Character) is
      begin
         if Last < Buf'Last then
            Last := @ + 1;
            Buf (Last) := Stage;
         end if;
      end Mark;

      function Sequence return String is (Buf (1 .. Last));

      procedure Reset is
      begin
         Last := 0;
         Buf := [others => ' '];
      end Reset;

   end Park_Tracker;

   The_Parked_Goroutine : Goroutine_Id;
   --  Captured at Spawn so the main test task can Unpark it.

   procedure Park_Body is
   begin
      Park_Tracker.Mark ('1');
      Park;
      Park_Tracker.Mark ('2');
   end Park_Body;

   procedure Self_Test_Unpark_Of_Never_Run is
      Other : Goroutine_Id;
   begin
      --  Goroutine body running on the only worker (Workers => 1), so
      --  Other cannot start before this body ends. The Unpark comes
      --  before Other has run at all; it must be kept, so that Other's
      --  Park returns at once and nobody has to wake it again.
      Other := Spawn (Park_Body'Access);
      Unpark (Other);
      Park_Tracker.Mark ('U');
   end Self_Test_Unpark_Of_Never_Run;

   --  ## Movable goroutines (ADR-0014, item 1)

   package STC renames Ada.Synchronous_Task_Control;

   function Pthread_Self return System.Address
     with Import, Convention => C, External_Name => "pthread_self";

   --  Two Unparks of oneself, then a Park: the first is kept and makes
   --  the Park return at once, the second is absorbed.
   procedure Self_Unpark_Body;

   procedure Self_Unpark_Body is
   begin
      The_Parked_Goroutine := Current;
      Unpark (Current);
      Unpark (Current);
      Park;
      Park_Tracker.Mark ('a');
      --  Only one of the two Unparks was kept: this Park must wait for
      --  the test task.
      Park;
      Park_Tracker.Mark ('b');
   end Self_Unpark_Body;

   --  The parking window: the hook stops the worker after the parking
   --  goroutine has switched back to it and before the park is
   --  committed, and lets the test Unpark in between.
   Window_Armed   : Boolean := False with Atomic;
   Window_Entered : STC.Suspension_Object;
   Window_Release : STC.Suspension_Object;

   procedure Window_Hook;

   procedure Window_Hook is
   begin
      if Window_Armed then
         Window_Armed := False;
         STC.Set_True (Window_Entered);
         STC.Suspend_Until_True (Window_Release);
      end if;
   end Window_Hook;

   --  A goroutine that parks once and records the thread it ran on
   --  before and after, and two that keep a worker each busy so the
   --  test decides which worker is free when the first is woken.
   Move_Pins      : Boolean := False with Atomic;
   Move_Parking   : Boolean := False with Atomic;
   Move_First     : System.Address := System.Null_Address with Atomic;
   Move_Second    : System.Address := System.Null_Address with Atomic;
   Holding_First  : Boolean := False with Atomic;
   Holding_Other  : Boolean := False with Atomic;
   Release_First  : Boolean := False with Atomic;
   Release_Other  : Boolean := False with Atomic;

   procedure Move_Body;
   procedure Hold_Body;

   procedure Move_Body is
   begin
      if Move_Pins then
         Pin;
      end if;
      Move_First := Pthread_Self;
      Move_Parking := True;
      Park;
      Move_Second := Pthread_Self;
      Unpin;
      Release_First := True;
   end Move_Body;

   procedure Hold_Body is
   begin
      if Pthread_Self = Move_First then
         Holding_First := True;
         while not Release_First loop
            null;
         end loop;
      else
         Holding_Other := True;
         while not Release_Other loop
            null;
         end loop;
      end if;
   end Hold_Body;

   --  Park Move_Body on one of two workers, then occupy both workers
   --  with Hold_Body. Returns with Move_Body parked (or its park in
   --  progress) and every worker busy.
   procedure Park_One_And_Hold_Both (Pins : Boolean);

   procedure Park_One_And_Hold_Both (Pins : Boolean) is
      Unused : Goroutine_Id;

      procedure Wait_For (Flag : not null access function return Boolean;
                          What : String);

      procedure Wait_For (Flag : not null access function return Boolean;
                          What : String) is
      begin
         for Try in 1 .. 20_000 loop
            exit when Flag.all;
            delay 0.0005;
         end loop;
         Assert (Flag.all, "timed out waiting for " & What);
      end Wait_For;

      function Parking return Boolean is (Move_Parking);
      function One_Held return Boolean is
        (Holding_First or else Holding_Other);
      function Both_Held return Boolean is
        (Holding_First and then Holding_Other);
   begin
      Move_Pins     := Pins;
      Move_Parking  := False;
      Move_First    := System.Null_Address;
      Move_Second   := System.Null_Address;
      Holding_First := False;
      Holding_Other := False;
      Release_First := False;
      Release_Other := False;
      Shutdown;
      Init (Workers => 2);
      The_Parked_Goroutine := Spawn (Move_Body'Access);
      Wait_For (Parking'Access, "the goroutine to park");
      --  One holder at a time: whichever worker the first lands on, the
      --  second can only land on the other.
      Unused := Spawn (Hold_Body'Access);
      Wait_For (One_Held'Access, "the first worker to be held");
      Unused := Spawn (Hold_Body'Access);
      Wait_For (Both_Held'Access, "both workers to be held");
   end Park_One_And_Hold_Both;

   --  ## Body_That_Raises — covers the Goroutine_Trampoline `when others`
   --
   --  A user body that raises is the only way to exercise the
   --  trampoline's exception arm: the trampoline catches and discards,
   --  then sets State => DONE so the worker reaps the cothread cleanly
   --  rather than hitting the unexpected-RUNNING-state Program_Error
   --  arm. Without that catch, a raising goroutine deadlocks Drain.
   --
   --  The arm is silent on purpose — propagating across the libco /
   --  C-convention boundary is undefined; Phase 4's panic-marshalling
   --  layer will surface the failure to the parent. For now, observing
   --  that Shutdown returns and the worker stays alive is the contract.
   procedure Body_That_Raises is
   begin
      raise Constraint_Error
        with "Goroutine body raise — exercises trampoline exception arm";
   end Body_That_Raises;

   --  ## Unrecovered goroutine exceptions
   --
   --  Goroutine_Trampoline hands an exception escaping a body to the
   --  installed Unhandled_Handler, else to Gada.Core.Process.Unhandled,
   --  which ends the process. The tests swap the process exit for
   --  Record_Exit (records the code and raises, as a real exit never
   --  returns; the trampoline drops that exception) and the handler
   --  for Record_Unhandled. Both run on the goroutine's worker; the
   --  tests read the results only after Shutdown has joined it.
   Exit_Called    : exception;
   Last_Exit_Code : Integer := -1;
   pragma Atomic (Last_Exit_Code);
   Handler_Saw    : Natural := 0;
   Handler_Raises : Boolean := False;
   Handler_Name   : String (1 .. 64) := (others => ' ');
   Handler_Len    : Natural := 0;

   procedure Record_Exit (Code : Integer);
   procedure Record_Exit (Code : Integer) is
   begin
      Last_Exit_Code := Code;
      raise Exit_Called;
   end Record_Exit;

   procedure Record_Unhandled (E : Ada.Exceptions.Exception_Occurrence);
   procedure Record_Unhandled (E : Ada.Exceptions.Exception_Occurrence) is
      N : constant String := Ada.Exceptions.Exception_Name (E);
   begin
      Handler_Saw := Handler_Saw + 1;
      Handler_Len := Natural'Min (N'Length, Handler_Name'Length);
      Handler_Name (1 .. Handler_Len) :=
        N (N'First .. N'First + Handler_Len - 1);
      if Handler_Raises then
         raise Program_Error with "scheduler_suite: handler raises";
      end if;
   end Record_Unhandled;

   --  An uncaught Go panic, as a transpiled goroutine whose frames
   --  recovered nothing lets it escape.
   procedure Body_That_Panics is
   begin
      Int_Panic.Do_Panic (7);
   end Body_That_Panics;

   --  A fresh goroutine has no panic state yet: taking the recover
   --  token (a function that calls recover() does so on entry) must
   --  read 0 without allocating it.
   Token_Seen : Integer := -1;
   pragma Atomic (Token_Seen);
   procedure Token_Probe_Body is
   begin
      Token_Seen := Int_Panic.Take_Recover_Token;
   end Token_Probe_Body;

   --  ## Syscall_Body — sub-item 3e
   --
   --  Mirrors Park_Body's shape but uses Enter_Syscall and a distinct
   --  pair of marker characters ('1', '3' rather than '1', '2') so a
   --  test that runs both Park_Body and Syscall_Body in sequence can
   --  tell their sequences apart in the shared Park_Tracker.
   procedure Syscall_Body is
   begin
      Park_Tracker.Mark ('1');
      Enter_Syscall;
      Park_Tracker.Mark ('3');
   end Syscall_Body;

   overriding function Name
     (T : Scheduler_Test) return AUnit.Message_String is
     (AUnit.Format ("Gada.Async.Scheduler suite (PKG=async.scheduler)"));

   overriding procedure Register_Tests (T : in out Scheduler_Test) is
      use AUnit.Test_Cases.Registration;
   begin
      Register_Routine
        (T, Test_Init_Shutdown_Empty'Access,
         "Init followed immediately by Shutdown drains a zero-"
         & "goroutine pool without raising");
      Register_Routine
        (T, Test_Shutdown_Without_Init_Is_Noop'Access,
         "Shutdown without a prior Init is the documented "
         & "idempotent no-op (matches Free on Context)");
      Register_Routine
        (T, Test_Single_Spawn_Runs_Body'Access,
         "Spawn (Body) actually runs Body — counter advances by "
         & "exactly one between Spawn and Shutdown return");
      Register_Routine
        (T, Test_Multiple_Spawns_All_Run'Access,
         "100 Spawns of Increment_Once leave Counter = 100 — "
         & "queue ordering doesn't drop or duplicate goroutines");
      Register_Routine
        (T, Test_Yield_Re_Schedules'Access,
         "A goroutine that calls Yield N times completes all N "
         & "iterations — the worker re-pushes YIELDED goroutines");
      Register_Routine
        (T, Test_Yield_From_Non_Goroutine_Is_Noop'Access,
         "Yield called from the main task (no current goroutine) "
         & "returns immediately and does not stall the test");
      Register_Routine
        (T, Test_Init_Twice_Raises'Access,
         "Init called twice without an intervening Shutdown raises "
         & "Program_Error — the precondition documented on Init");
      Register_Routine
        (T, Test_Collections_During_Faults'Access,
         "cells survive collections that stop a goroutine in GNAT's"
         & " fault handler");
      Register_Routine
        (T, Test_Collections_During_Switches'Access,
         "cells on goroutine stacks survive collections landing in a"
         & " switch");
      Register_Routine
        (T, Test_Spawn_Before_Init_Raises'Access,
         "Spawn called before Init raises Program_Error — the "
         & "precondition documented on Spawn");
      Register_Routine
        (T, Test_Pool_Distributes_Across_Workers'Access,
         "Init (Workers => 2) + Spawn N: goroutines actually land "
         & "on >= 2 distinct worker tasks (sub-item 3b)");
      Register_Routine
        (T, Test_Init_Default_Number_Of_CPUs'Access,
         "Init () with no args sizes the pool to Number_Of_CPUs "
         & "(exercises the Workers => 0 default branch)");
      Register_Routine
        (T, Test_Park_Unpark_Round_Trip'Access,
         "Park suspends the calling goroutine; Unpark from the main "
         & "task resumes it on its bound worker (sub-item 3d)");
      Register_Routine
        (T, Test_Park_From_Non_Goroutine_Is_Noop'Access,
         "Park from the main task (no current goroutine) returns "
         & "immediately and does not stall the test");
      Register_Routine
        (T, Test_Unpark_Of_No_Goroutine_Is_Noop'Access,
         "Unpark on No_Goroutine returns cleanly (documented no-op "
         & "for generated code that may carry a null handle)");
      Register_Routine
        (T, Test_Unpark_Before_Park_Is_Kept'Access,
         "an Unpark that comes before the Park (even before the"
         & " goroutine has run) is kept: the Park returns at once");
      Register_Routine
        (T, Test_Unpark_In_The_Parking_Window'Access,
         "an Unpark that arrives after the goroutine switched out and"
         & " before its worker committed the park still wakes it");
      Register_Routine
        (T, Test_Park_Unpark_Pairs_With_The_Window_Held_Open'Access,
         "8 pairs hand a turn over 2,000 times with Park and Unpark on"
         & " 4 workers while the parking window is held open");
      Register_Routine
        (T, Test_Woken_Goroutine_Moves_To_A_Free_Worker'Access,
         "a woken goroutine resumes on a free worker's thread, not"
         & " the busy one it parked on");
      Register_Routine
        (T, Test_Goroutine_Behind_A_Busy_Worker_Is_Stolen'Access,
         "a goroutine queued behind a worker that computes is taken by"
         & " an idle worker");
      Register_Routine
        (T, Test_More_Goroutines_Than_A_Ring_Holds'Access,
         "320 goroutines on one worker, more than its ring holds, all"
         & " finish");
      Register_Routine
        (T, Test_Ring_Is_Not_Starved_By_A_Pair_In_Run_Next'Access,
         "a goroutine in the ring gets turns while two others hand off"
         & " through Run_Next");
      Register_Routine
        (T, Test_Pinned_Goroutine_Yields_On_Its_Worker'Access,
         "a pinned goroutine that yields stays on its worker's thread");
      Register_Routine
        (T, Test_Global_Queue_Is_Not_Starved_By_A_Busy_Ring'Access,
         "a goroutine in the global queue gets a turn from a worker"
         & " whose ring is refilled at every pick");
      Register_Routine
        (T, Test_Pinned_Goroutine_Stays_On_Its_Worker'Access,
         "a pinned goroutine waits for its own worker and resumes on"
         & " the same thread");
      Register_Routine
        (T, Test_Enter_Exit_Syscall_Round_Trip'Access,
         "Enter_Syscall suspends the calling goroutine; Exit_Syscall "
         & "from another task resumes it on its bound worker (sub-"
         & "item 3e — Park/Unpark equivalents under separate symbols)");
      Register_Routine
        (T, Test_Syscall_Doesnt_Stall_Siblings'Access,
         "While a goroutine is in Enter_Syscall on Workers => 2, the "
         & "scheduler still runs other goroutines to completion on "
         & "the free worker (sub-item 3e verify gate)");
      Register_Routine
        (T, Test_Multi_Worker_Increments_Are_Exact'Access,
         "8 goroutines x 10000 Increment_Once on Workers => 4 leave "
         & "Counter = 80000 exactly — the shared counter the multi-"
         & "worker tests poll loses no concurrent increment");
      Register_Routine
        (T, Test_Goroutine_Body_That_Raises_Is_Reaped_Cleanly'Access,
         "A goroutine whose body raises is reaped without taking the "
         & "worker down — Shutdown returns and a follow-up goroutine "
         & "still runs (covers Goroutine_Trampoline's exception arm)");
      Register_Routine
        (T, Test_Unhandled_Handler_Sees_Goroutine_Exception'Access,
         "Set_Unhandled_Handler: the handler gets the goroutine's "
         & "exception; one that raises is contained and reaped");
      Register_Routine
        (T, Test_Goroutine_Panic_Exits_Through_Panic_Instance'Access,
         "An unrecovered panic in a goroutine exits 2 through the "
         & "panic instance's Goroutine_Exit (lang_goroutine_panic)");
      Register_Routine
        (T, Test_Panic_Isolation_Across_Goroutines'Access,
         "100 concurrent panicking goroutines on Workers => 4 each "
         & "Recover their own panic value — panic state is per-"
         & "goroutine, not a shared/global or TLS stack");
      Register_Routine
        (T, Test_Panic_Main_Fallback'Access,
         "Do_Panic / Recover from the main task (no current goroutine) "
         & "route via Main_Local_Storage — keeps the v1 single-"
         & "threaded panic path working post-promotion");
      Register_Routine
        (T, Test_Closure_Roundtrip_Across_Goroutines'Access,
         "100 spawns with distinct (A, B) closure payloads each read "
         & "back their own pair via Closure (Current) — Spawn's opaque "
         & "payload round-trips without cross-contamination");
      Register_Routine
        (T, Test_Closure_Of_No_Goroutine_Is_Null'Access,
         "Closure (No_Goroutine) returns Null_Address — generated "
         & "Go_Worker code can call Closure (Current) unconditionally");
      Register_Routine
        (T, Test_Yield_Loop_Runs_Unparked_Goroutine'Access,
         "A goroutine yield-looping on a worker does not starve a "
         & "goroutine Unpark'd into the global queue (select-poll "
         & "receiver vs the sender it unparked; lang_chan_stream)");
      Register_Routine
        (T, Test_Yield_Loop_Runs_Fresh_Spawn'Access,
         "A goroutine yield-looping on the only worker does not "
         & "starve a goroutine freshly spawned into the shared queue");
      Register_Routine
        (T, Test_Parked_Goroutine_Stack_Is_Scanned'Access,
         "cells only on a parked goroutine's stack survive a collection");
      Register_Routine
        (T, Test_Pending_Spawn_Payload_Is_Scanned'Access,
         "cells only in a not-yet-started goroutine's payload survive a"
         & " collection");
      Register_Routine
        (T, Test_Goroutine_Secondary_Stack_Is_Scanned'Access,
         "cells only on a goroutine's secondary stack survive a"
         & " collection, parked and running");
      Register_Routine
        (T, Test_Goroutines_Do_Not_Share_A_Secondary_Stack'Access,
         "goroutines that yield with String temporaries live keep them");
      Register_Routine
        (T, Test_Spawn_From_Plain_Task_Under_Collection'Access,
         "Spawn from a task libgc does not know is safe while the main"
         & " task collects");
      Register_Routine
        (T, Test_Worker_Allocation_Stress_Under_Collection'Access,
         "goroutines on 4 workers build collected lists intact while"
         & " collections run from main and from goroutines");
   end Register_Tests;

   procedure Test_Init_Shutdown_Empty
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      --  Defensive: a previous test that raised before its own Shutdown
      --  could leave the scheduler initialised. AUnit doesn't guarantee
      --  ordering, and Init-twice is a precondition violation; the
      --  shutdown-when-not-init contract is documented as no-op so
      --  this is always safe.
      Shutdown;
      Init (Workers => 1);
      Shutdown;
      --  Reached here without raising = success. The goroutine pool
      --  drained correctly with zero work in flight.
      Assert (True, "Init+Shutdown completed without raising");
   end Test_Init_Shutdown_Empty;

   procedure Test_Shutdown_Without_Init_Is_Noop
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      --  Documented contract: Shutdown without prior Init is a no-op.
      --  A regression that raised here would break clean teardown
      --  paths in higher layers (the user's main() may call Shutdown
      --  on every exit branch even when Init was guarded by a
      --  conditional that didn't fire).
      Shutdown;
      Assert (True, "Shutdown without Init returned cleanly");
   end Test_Shutdown_Without_Init_Is_Noop;

   procedure Test_Single_Spawn_Runs_Body
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Unused_G : Goroutine_Id;
   begin
      Counter := 0;
      Shutdown;  --  defensive: prior-test leftover wouldn't survive Init
      Init (Workers => 1);
      Unused_G := Spawn (Increment_Once'Access);
      Shutdown;
      Assert (Counter = 1,
              "Increment_Once body did not run; Counter ="
              & Counter'Image);
   end Test_Single_Spawn_Runs_Body;

   procedure Test_Multiple_Spawns_All_Run
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Unused_G : Goroutine_Id;
   begin
      Counter := 0;
      Shutdown;
      Init (Workers => 1);
      for Iteration in 1 .. 100 loop
         Unused_G := Spawn (Increment_Once'Access);
      end loop;
      Shutdown;
      Assert (Counter = 100,
              "Expected Counter = 100, got" & Counter'Image);
   end Test_Multiple_Spawns_All_Run;

   procedure Test_Yield_Re_Schedules
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Unused_G : Goroutine_Id;
   begin
      Yields_Run := 0;
      Yield_Done := False;
      Shutdown;
      Init (Workers => 1);
      Unused_G := Spawn (Yield_Then_Mark'Access);
      Shutdown;
      Assert (Yields_Run = Yield_Iterations,
              "Expected" & Yield_Iterations'Image
              & " yield iterations, got" & Yields_Run'Image);
      Assert (Yield_Done,
              "Yield_Then_Mark did not reach the post-loop marker");
   end Test_Yield_Re_Schedules;

   procedure Test_Yield_From_Non_Goroutine_Is_Noop
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      --  Init bumps the scheduler online but we never Spawn, so the
      --  main test task is not a goroutine context. Yield must early-
      --  exit. A regression that called Switch_To on a null
      --  Worker_Ctx would either raise or hang here.
      Shutdown;
      Init (Workers => 1);
      Gada.Async.Scheduler.Yield;
      Shutdown;
      Assert (True, "Yield from main task returned cleanly");
   end Test_Yield_From_Non_Goroutine_Is_Noop;

   procedure Test_Init_Twice_Raises
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Raised : Boolean := False;
   begin
      Shutdown;
      Init (Workers => 1);
      begin
         Init (Workers => 1);
      exception
         when Program_Error =>
            Raised := True;
      end;
      Shutdown;
      Assert (Raised,
              "Init called twice without Shutdown should raise "
              & "Program_Error");
   end Test_Init_Twice_Raises;

   --  Workers do nothing but switch while the main thread collects, so
   --  collections stop threads at every point of a switch. Each goroutine
   --  holds collected cells only on its own stack.
   Switch_Bad  : Natural := 0 with Atomic;
   Switch_Stop : Boolean := False with Atomic;
   Switch_Ran  : Natural := 0 with Atomic;

   procedure Switching_Holder;
   procedure Switching_Holder is
      Cells : Addr_Array;
      Refs  : Ref_Array;
   begin
      Fill (Cells, Refs);
      while not Switch_Stop loop
         Yield;
      end loop;
      if Intact_Count (Cells) /= N_Cells
        or else Collected_Count (Refs) /= 0
      then
         Switch_Bad := Switch_Bad + 1;
      end if;
      Switch_Ran := Switch_Ran + 1;
   end Switching_Holder;

   procedure Test_Collections_During_Switches
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      G : Goroutine_Id;
      pragma Unreferenced (G);
   begin
      Switch_Bad  := 0;
      Switch_Ran  := 0;
      Switch_Stop := False;
      Init (Workers => 4);
      for I in 1 .. 16 loop
         G := Spawn (Switching_Holder'Access);
      end loop;
      for I in 1 .. 500 loop
         Gada.Core.Memory.Collect;
      end loop;
      Switch_Stop := True;
      Shutdown;
      Assert (Switch_Ran > 0 and then Switch_Bad = 0,
              "goroutines that lost cells:" & Switch_Bad'Image);
   end Test_Collections_During_Switches;

   --  GNAT's SIGSEGV handler runs on an alternate signal stack. A
   --  collection that stops a worker there must still scan the goroutine.
   --  The goroutines never yield, so no switch saved a pointer for them,
   --  and their cells are refilled after every check.
   Fault_Count : Natural := 0 with Atomic;

   procedure Faulting_Holder;
   procedure Faulting_Holder is
      package Bytes is new System.Address_To_Access_Conversions (Integer);
      Cells : Addr_Array;
      Refs  : Ref_Array;
      Sink  : Integer := 0;
      pragma Volatile (Sink);
   begin
      while not Switch_Stop loop
         Fill (Cells, Refs);
         for I in 1 .. 200 loop
            begin
               Sink := Bytes.To_Pointer
                 (System.Storage_Elements.To_Address (16)).all;
            exception
               when others =>
                  Fault_Count := Fault_Count + 1;
            end;
         end loop;
         if Intact_Count (Cells) /= N_Cells
           or else Collected_Count (Refs) /= 0
         then
            Switch_Bad := Switch_Bad + 1;
         end if;
      end loop;
   end Faulting_Holder;

   procedure Test_Collections_During_Faults
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      G : Goroutine_Id;
      pragma Unreferenced (G);
      use type Ada.Real_Time.Time;
      Wanted_Faults : constant := 1_000;
      Deadline      : constant Ada.Real_Time.Time :=
        Ada.Real_Time.Clock + Ada.Real_Time.Seconds (30);
   begin
      Switch_Bad  := 0;
      Switch_Stop := False;
      Fault_Count := 0;
      Init (Workers => 3);
      for I in 1 .. 3 loop
         G := Spawn (Faulting_Holder'Access);
      end loop;
      --  Collect only while the goroutines fault, and until they have
      --  faulted many times: a fixed number of collections could all run
      --  before the goroutines started. The deadline only bounds a hang.
      while Fault_Count = 0 and then Ada.Real_Time.Clock < Deadline loop
         delay 0.001;
      end loop;
      while Fault_Count < Wanted_Faults
        and then Ada.Real_Time.Clock < Deadline
      loop
         Gada.Core.Memory.Collect;
      end loop;
      Switch_Stop := True;
      Shutdown;
      Assert (Fault_Count >= Wanted_Faults and then Switch_Bad = 0,
              "goroutines that lost cells:" & Switch_Bad'Image
              & ", faults:" & Fault_Count'Image);
   end Test_Collections_During_Faults;

   procedure Test_Spawn_Before_Init_Raises
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Raised   : Boolean := False;
      Unused_G : Goroutine_Id;
   begin
      Shutdown;  --  ensure not initialised
      begin
         Unused_G := Spawn (Increment_Once'Access);
      exception
         when Program_Error =>
            Raised := True;
      end;
      Assert (Raised,
              "Spawn before Init should raise Program_Error");
   end Test_Spawn_Before_Init_Raises;

   procedure Test_Pool_Distributes_Across_Workers
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      use type Ada.Real_Time.Time;
      Unused_G : Goroutine_Id;
      --  Sub-item 3b's verify gate: distribution observed across >= 2
      --  workers. The first goroutine holds its worker until another
      --  worker runs one, so a pool that distributes always passes and
      --  one that does not fails at the deadline.
      --
      --  Distinct >= 2 is the property under test. The exact partition
      --  is non-deterministic by design — Go's scheduler is similarly
      --  permissive about which goroutine lands on which P.
      N_Spawns : constant := 100;
   begin
      Worker_Recorder.Reset;
      Record_Deadline := Ada.Real_Time.Clock + Ada.Real_Time.Seconds (30);
      Shutdown;
      Init (Workers => 2);
      for Iteration in 1 .. N_Spawns loop
         Unused_G := Spawn (Record_Current_Worker'Access);
      end loop;
      Shutdown;
      Assert (Worker_Recorder.Distinct_Count >= 2,
              "Expected goroutines to run on >= 2 worker tasks; saw"
              & Worker_Recorder.Distinct_Count'Image
              & " distinct task ids across" & N_Spawns'Image
              & " spawns");
   end Test_Pool_Distributes_Across_Workers;

   procedure Test_Init_Default_Number_Of_CPUs
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      --  Init () with no args should size the worker pool to
      --  System.Multiprocessors.Number_Of_CPUs — that's the Workers => 0
      --  default branch in Init's body. Every other test passes Workers
      --  explicitly (1 for deterministic single-worker, 2 for the
      --  multi-worker distribution test), so without this test the
      --  Number_Of_CPUs branch is uncovered. We don't Spawn anything;
      --  the worker pool comes up, has nothing to do, and is torn down.
      --  The property under test is "Init + Shutdown with default
      --  Workers count completes without raising".
      Shutdown;
      Init;
      Shutdown;
      Assert (True, "Init+Shutdown with default Workers count completed");
   end Test_Init_Default_Number_Of_CPUs;

   procedure Test_Park_Unpark_Round_Trip
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      --  Park_Body marks '1', Parks, marks '2'. Worker observes
      --  PARKED state on Switch_To return, leaves G in limbo (does
      --  not re-enqueue). Main task waits for Park_Tracker = "1"
      --  (which proves the goroutine ran and parked), then Unparks
      --  via the saved Goroutine_Id. The worker's next pick
      --  wakes (Inject_Local just landed), G resumes from Park's
      --  Switch_To, runs Mark ('2'), returns naturally, gets reaped.
      --
      --  After Shutdown, Park_Tracker.Sequence must be exactly "12".
      --  Workers => 1 because: (a) the test isn't about distribution,
      --  (b) Park_Tracker is shared state that single-worker
      --  serialises trivially.
      Park_Tracker.Reset;
      Shutdown;
      Init (Workers => 1);
      The_Parked_Goroutine := Spawn (Park_Body'Access);

      --  Wait for the goroutine to reach Park. We use a brief
      --  bounded delay loop rather than a fixed sleep — fast on
      --  warm caches, still bounded if the host is heavily loaded.
      --  The goroutine reaches Mark ('1') very quickly (sub-ms), but
      --  the ceiling is 5 s (5_000 × 1 ms, the bound the other suites
      --  use): if this wait gave up early on a loaded host, the
      --  goroutine would park after the Assert and never be Unpark'd,
      --  and the next test's Shutdown would hang on it.
      for Attempt in 1 .. 5_000 loop
         exit when Park_Tracker.Sequence = "1";
         delay 0.001;
      end loop;
      Assert (Park_Tracker.Sequence = "1",
              "Park_Body did not reach Park before timeout; "
              & "Sequence = '" & Park_Tracker.Sequence & "'");

      Unpark (The_Parked_Goroutine);
      Shutdown;
      Assert (Park_Tracker.Sequence = "12",
              "Expected Park_Tracker = '12', got '"
              & Park_Tracker.Sequence & "'");
   end Test_Park_Unpark_Round_Trip;

   procedure Test_Park_From_Non_Goroutine_Is_Noop
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      --  Park called from the main test task (no current goroutine)
      --  must early-exit. A regression that called Switch_To on a
      --  null Worker_Ctx would either raise or hang.
      Shutdown;
      Init (Workers => 1);
      Gada.Async.Scheduler.Park;
      Shutdown;
      Assert (True, "Park from main task returned cleanly");
   end Test_Park_From_Non_Goroutine_Is_Noop;

   procedure Test_Unpark_Of_No_Goroutine_Is_Noop
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      --  Unpark on the No_Goroutine sentinel must early-exit. This
      --  matches the contract on Free for Gada.Async.Context.Null_Context
      --  and lets generated code call Unpark unconditionally on a
      --  handle field that may or may not have been Spawn'd.
      Shutdown;
      Init (Workers => 1);
      Unpark (No_Goroutine);
      Shutdown;
      Assert (True, "Unpark (No_Goroutine) returned cleanly");
   end Test_Unpark_Of_No_Goroutine_Is_Noop;

   procedure Test_Unpark_Before_Park_Is_Kept
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Unused_G : Goroutine_Id;
   begin
      --  Drives Self_Test_Unpark_Of_Never_Run inside a goroutine on
      --  the only worker. If the early Unpark were lost, Park_Body
      --  would park for good and Shutdown would never return.
      Park_Tracker.Reset;
      Shutdown;
      Init (Workers => 1);
      Unused_G := Spawn (Self_Test_Unpark_Of_Never_Run'Access);
      Shutdown;
      Assert (Park_Tracker.Sequence = "U12",
              "Expected Park_Tracker = 'U12' (Unpark before the"
              & " goroutine ran, then its Park returning at once), got '"
              & Park_Tracker.Sequence & "'");

      --  The same on oneself, with a second Unpark that is absorbed.
      Park_Tracker.Reset;
      Init (Workers => 1);
      Unused_G := Spawn (Self_Unpark_Body'Access);
      for Attempt in 1 .. 2_000 loop
         exit when Park_Tracker.Sequence = "a";
         delay 0.001;
      end loop;
      --  Long enough for a second, wrongly kept Unpark to show.
      delay 0.05;
      Assert (Park_Tracker.Sequence = "a",
              "expected the first Park to return and the second to"
              & " wait (two Unparks must not release two Parks); got '"
              & Park_Tracker.Sequence & "'");
      Unpark (The_Parked_Goroutine);
      Shutdown;
      Assert (Park_Tracker.Sequence = "ab",
              "the second Park did not return after its own Unpark;"
              & " got '" & Park_Tracker.Sequence & "'");
   end Test_Unpark_Before_Park_Is_Kept;

   procedure Test_Unpark_In_The_Parking_Window
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      --  The goroutine has switched back to its worker, and the worker
      --  has not yet committed the park, when the Unpark arrives. The
      --  worker must notice and queue the goroutine itself; before
      --  ADR-0014 the Unpark queued it there and then, which is only
      --  safe while no other worker can pick it up.
      Park_Tracker.Reset;
      Shutdown;
      Init (Workers => 2);
      Window_Armed := True;
      Set_Parking_Hook (Window_Hook'Access);
      The_Parked_Goroutine := Spawn (Park_Body'Access);
      STC.Suspend_Until_True (Window_Entered);
      Assert (Park_Tracker.Sequence = "1",
              "the hook ran before the goroutine reached Park: '"
              & Park_Tracker.Sequence & "'");
      Unpark (The_Parked_Goroutine);
      STC.Set_True (Window_Release);
      Shutdown;
      Set_Parking_Hook (null);
      Assert (Park_Tracker.Sequence = "12",
              "a goroutine unparked inside the parking window did not"
              & " resume; got '" & Park_Tracker.Sequence & "'");
   end Test_Unpark_In_The_Parking_Window;

   --  Pairs of goroutines hand a turn back and forth with nothing but
   --  Park and Unpark, on four workers, while a hook makes every
   --  worker linger between a parking goroutine's switch and the
   --  commit of its park. Every ordering of Unpark against Park gets
   --  exercised: before it, inside the window, after it.
   Pair_Count : constant := 8;
   Pair_Turns : constant := 2_000;

   type Turn_Array is array (1 .. Pair_Count) of Natural
     with Atomic_Components;
   type Id_Array is array (1 .. 2 * Pair_Count) of Goroutine_Id;

   Pair_Turn   : Turn_Array := [others => 0];
   Pair_Ids    : Id_Array;
   Pair_Ready  : Boolean := False with Atomic;
   Pair_Moves  : aliased Atomic_Count := 0;
   Pair_Done   : aliased Atomic_Count := 0;
   Linger_Sink : Natural := 0 with Volatile;

   procedure Linger_Hook;
   procedure Pair_Body;

   procedure Linger_Hook is
   begin
      for I in 1 .. 300 loop
         Linger_Sink := I;
      end loop;
   end Linger_Hook;

   procedure Pair_Body is
      --  Slots 2P-1 and 2P are pair P; the odd one moves on even turns.
      Slot    : Positive := 1;
      Pair    : Positive;
      Parity  : Natural;
      Partner : Positive;
      Thread  : System.Address := Pthread_Self;
   begin
      while not Pair_Ready loop
         Yield;
      end loop;
      --  Pair_Ids is in spawn order, which is not the order the
      --  goroutines start in: find this goroutine's own entry.
      while Pair_Ids (Slot) /= Current loop
         Slot := Slot + 1;
      end loop;
      Pair    := (Slot + 1) / 2;
      Parity  := (Slot + 1) mod 2;
      Partner := (if Slot mod 2 = 1 then Slot + 1 else Slot - 1);
      loop
         --  A Park may return for an Unpark given on an earlier turn,
         --  so the turn itself is what is waited for.
         while Pair_Turn (Pair) < Pair_Turns
           and then Pair_Turn (Pair) mod 2 /= Parity
         loop
            Park;
            if Pthread_Self /= Thread then
               Thread := Pthread_Self;
               Count_Ops.Atomic_Add (Pair_Moves, 1);
            end if;
         end loop;
         exit when Pair_Turn (Pair) >= Pair_Turns;
         Pair_Turn (Pair) := Pair_Turn (Pair) + 1;
         Unpark (Pair_Ids (Partner));
      end loop;
      Count_Ops.Atomic_Add (Pair_Done, 1);
      --  Stay alive until every goroutine has made its last Unpark:
      --  a finished goroutine's record is freed, and the partner's
      --  final Unpark may still be on its way.
      while Natural (Pair_Done) < 2 * Pair_Count loop
         Yield;
      end loop;
   end Pair_Body;

   procedure Test_Park_Unpark_Pairs_With_The_Window_Held_Open
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      Pair_Turn  := [others => 0];
      Pair_Ready := False;
      Pair_Moves := 0;
      Pair_Done  := 0;
      Shutdown;
      Init (Workers => 4);
      Set_Parking_Hook (Linger_Hook'Access);
      for I in Pair_Ids'Range loop
         Pair_Ids (I) := Spawn (Pair_Body'Access);
      end loop;
      Pair_Ready := True;
      Shutdown;
      Set_Parking_Hook (null);
      Assert (Natural (Pair_Done) = 2 * Pair_Count,
              "goroutines that finished:" & Pair_Done'Image);
      for P in Pair_Turn'Range loop
         Assert (Pair_Turn (P) = Pair_Turns,
                 "pair" & P'Image & " stopped at turn"
                 & Natural'Image (Pair_Turn (P)));
      end loop;
      Ada.Text_IO.Put_Line
        ("    [info] wake-ups that resumed on another thread:"
         & Pair_Moves'Image & " of about"
         & Integer'Image (Pair_Count * Pair_Turns));
   end Test_Park_Unpark_Pairs_With_The_Window_Held_Open;

   procedure Test_Woken_Goroutine_Moves_To_A_Free_Worker
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      Park_One_And_Hold_Both (Pins => False);
      --  Free the worker the goroutine did NOT park on, then wake it:
      --  that worker is the only one that can take it.
      Release_Other := True;
      Unpark (The_Parked_Goroutine);
      Shutdown;
      Assert (Move_Second /= System.Null_Address,
              "the woken goroutine did not resume");
      Assert (Move_Second /= Move_First,
              "the woken goroutine resumed on the thread it parked on,"
              & " which was busy");
   end Test_Woken_Goroutine_Moves_To_A_Free_Worker;

   --  The review of step 2 found that a goroutine queued for a worker
   --  which then computes waited for that worker (finding 14). Now a
   --  goroutine woken by another lands in the waker's own ring; if
   --  the waker goes on computing, an idle worker must steal it.
   Behind_Id       : Goroutine_Id;
   Behind_Parked   : Boolean := False with Atomic;
   Behind_Resumed  : System.Address := System.Null_Address with Atomic;
   Behind_Holder   : System.Address := System.Null_Address with Atomic;
   Behind_Release  : Boolean := False with Atomic;

   procedure Behind_Park_Body;
   procedure Behind_Wake_And_Hold;

   procedure Behind_Park_Body is
   begin
      Behind_Id := Current;
      Behind_Parked := True;
      Park;
      Behind_Resumed := Pthread_Self;
   end Behind_Park_Body;

   procedure Behind_Wake_And_Hold is
   begin
      Unpark (Behind_Id);          --  into this worker's own ring
      Behind_Holder := Pthread_Self;
      while not Behind_Release loop
         null;                     --  and the worker stays busy
      end loop;
   end Behind_Wake_And_Hold;

   procedure Test_Goroutine_Behind_A_Busy_Worker_Is_Stolen
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Unused : Goroutine_Id;
   begin
      Behind_Parked  := False;
      Behind_Resumed := System.Null_Address;
      Behind_Holder  := System.Null_Address;
      Behind_Release := False;
      Shutdown;
      Init (Workers => 2);
      Unused := Spawn (Behind_Park_Body'Access);
      for Try in 1 .. 20_000 loop
         exit when Behind_Parked;
         delay 0.0005;
      end loop;
      delay 0.01;   --  let the park be committed and the workers sleep
      Unused := Spawn (Behind_Wake_And_Hold'Access);
      for Try in 1 .. 20_000 loop
         exit when Behind_Resumed /= System.Null_Address;
         delay 0.0005;
      end loop;
      declare
         Resumed : constant System.Address := Behind_Resumed;
         Holder  : constant System.Address := Behind_Holder;
      begin
         Behind_Release := True;
         Shutdown;
         Assert (Resumed /= System.Null_Address,
                 "a goroutine queued behind a worker that computes was"
                 & " not taken by the idle worker");
         Assert (Resumed /= Holder,
                 "it resumed on the busy worker's thread");
      end;
   end Test_Goroutine_Behind_A_Busy_Worker_Is_Stolen;

   --  More goroutines than a ring holds, on one worker, and every
   --  way a goroutine reaches a queue:
   --    * the main task spawns while the worker is held busy, so the
   --      global queue fills and the worker later takes a share of it
   --      into its ring in one go;
   --    * a goroutine spawns 300 more: 256 fill its ring and the rest
   --      overflow to the global queue;
   --    * that goroutine then yields into the full ring and overflows
   --      too.
   --  All of them must run to the end.
   Crowd_Size    : constant := 300;
   Crowd_Early   : constant := 20;
   Crowd_Turns   : constant := 5;
   Crowd_Done    : aliased Atomic_Count := 0;
   Crowd_Held    : Boolean := False with Atomic;
   Crowd_Release : Boolean := False with Atomic;

   procedure Crowd_Body;
   procedure Crowd_Holder;
   procedure Crowd_Spawner;

   procedure Crowd_Body is
   begin
      for I in 1 .. Crowd_Turns loop
         Yield;
      end loop;
      Count_Ops.Atomic_Add (Crowd_Done, 1);
   end Crowd_Body;

   procedure Crowd_Holder is
   begin
      Crowd_Held := True;
      while not Crowd_Release loop
         null;
      end loop;
   end Crowd_Holder;

   procedure Crowd_Spawner is
      Unused : Goroutine_Id;
   begin
      for I in 1 .. Crowd_Size loop
         Unused := Spawn (Crowd_Body'Access);
      end loop;
      Yield;
      Count_Ops.Atomic_Add (Crowd_Done, 1);
   end Crowd_Spawner;

   procedure Test_More_Goroutines_Than_A_Ring_Holds
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Unused : Goroutine_Id;
   begin
      Crowd_Done    := 0;
      Crowd_Held    := False;
      Crowd_Release := False;
      Shutdown;
      Init (Workers => 1);
      Unused := Spawn (Crowd_Holder'Access);
      for Try in 1 .. 20_000 loop
         exit when Crowd_Held;
         delay 0.0005;
      end loop;
      for I in 1 .. Crowd_Early loop
         Unused := Spawn (Crowd_Body'Access);
      end loop;
      Unused := Spawn (Crowd_Spawner'Access);
      Crowd_Release := True;
      Shutdown;
      Assert (Natural (Crowd_Done) = Crowd_Size + Crowd_Early + 1,
              "goroutines that finished:" & Crowd_Done'Image);
   end Test_More_Goroutines_Than_A_Ring_Holds;

   --  A pinned goroutine that yields must come back on its own
   --  worker's thread, with the other worker idle and looking for
   --  work the whole time.
   Pin_Yield_Moved : Boolean := False with Atomic;
   Pin_Yield_Ran   : Boolean := False with Atomic;

   procedure Pin_Yield_Body;

   procedure Pin_Yield_Body is
      Thread : constant System.Address := Pthread_Self;
   begin
      Pin;
      for I in 1 .. 200 loop
         Yield;
         if Pthread_Self /= Thread then
            Pin_Yield_Moved := True;
         end if;
      end loop;
      Unpin;
      Pin_Yield_Ran := True;
   end Pin_Yield_Body;

   procedure Test_Pinned_Goroutine_Yields_On_Its_Worker
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Unused : Goroutine_Id;
   begin
      Pin_Yield_Moved := False;
      Pin_Yield_Ran   := False;
      Shutdown;
      Init (Workers => 2);
      Unused := Spawn (Pin_Yield_Body'Access);
      Shutdown;
      Assert (Pin_Yield_Ran, "the pinned goroutine did not finish");
      Assert (not Pin_Yield_Moved,
              "a pinned goroutine came back from Yield on another thread");
   end Test_Pinned_Goroutine_Yields_On_Its_Worker;

   --  A goroutine waiting in the global queue must get a turn from a
   --  worker whose own ring is never empty. Two goroutines hand a
   --  turn back and forth on the only worker (each wake-up lands in
   --  its ring), and a third is spawned into the global queue.
   Fair_Turn    : Natural := 0 with Atomic;
   Fair_Ids     : array (0 .. 1) of Goroutine_Id;
   Fair_Ready   : Boolean := False with Atomic;
   Fair_Ran     : Boolean := False with Atomic;
   Fair_Gave_Up : Boolean := False with Atomic;
   Fair_Done    : aliased Atomic_Count := 0;
   Fair_Limit   : constant := 200_000;

   procedure Fair_Pair_Body;
   procedure Fair_Third_Body;

   procedure Fair_Pair_Body is
      Me : Natural := 0;
   begin
      while not Fair_Ready loop
         Yield;
      end loop;
      if Fair_Ids (1) = Current then
         Me := 1;
      end if;
      loop
         while not Fair_Ran and then Fair_Turn < Fair_Limit
           and then Fair_Turn mod 2 /= Me
         loop
            Park;
         end loop;
         exit when Fair_Ran or else Fair_Turn >= Fair_Limit;
         Fair_Turn := Fair_Turn + 1;
         Unpark (Fair_Ids (1 - Me));
      end loop;
      if not Fair_Ran then
         Fair_Gave_Up := True;
      end if;
      --  Release the partner if it is parked, then stay alive until it
      --  has made its own last Unpark (see Pair_Body).
      Unpark (Fair_Ids (1 - Me));
      Count_Ops.Atomic_Add (Fair_Done, 1);
      while Natural (Fair_Done) < 2 loop
         Yield;
      end loop;
   end Fair_Pair_Body;

   procedure Fair_Third_Body is
   begin
      Fair_Ran := True;
   end Fair_Third_Body;

   procedure Test_Global_Queue_Is_Not_Starved_By_A_Busy_Ring
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Unused : Goroutine_Id;
   begin
      Fair_Turn    := 0;
      Fair_Ready   := False;
      Fair_Ran     := False;
      Fair_Gave_Up := False;
      Fair_Done    := 0;
      Shutdown;
      Init (Workers => 1);
      Fair_Ids (0) := Spawn (Fair_Pair_Body'Access);
      Fair_Ids (1) := Spawn (Fair_Pair_Body'Access);
      Fair_Ready := True;
      --  Let the hand-off get going, so that the worker's ring is
      --  what feeds it, then queue the third goroutine.
      for Attempt in 1 .. 2_000 loop
         exit when Fair_Turn > 100;
         delay 0.001;
      end loop;
      Unused := Spawn (Fair_Third_Body'Access);
      Shutdown;
      Assert (Fair_Ran, "the goroutine in the global queue never ran");
      Assert (not Fair_Gave_Up,
              "the goroutine in the global queue got no turn in"
              & Integer'Image (Fair_Limit) & " hand-offs");
   end Test_Global_Queue_Is_Not_Starved_By_A_Busy_Ring;

   --  Two goroutines that hand a turn back and forth keep Run_Next
   --  of the only worker full: each wakes the other and parks. A
   --  third that only yields sits in the ring. It must get turns all
   --  the same (the bound on picks from Run_Next in a row).
   Streak_Yields : Natural := 0 with Atomic;
   Streak_Wanted : constant := 100;

   procedure Streak_Yielder;

   procedure Streak_Yielder is
   begin
      while not Fair_Ran loop
         Yield;
         Streak_Yields := Streak_Yields + 1;
         if Streak_Yields >= Streak_Wanted then
            Fair_Ran := True;   --  lets the pair stop
         end if;
      end loop;
   end Streak_Yielder;

   procedure Test_Ring_Is_Not_Starved_By_A_Pair_In_Run_Next
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Unused : Goroutine_Id;
   begin
      Fair_Turn     := 0;
      Fair_Ready    := False;
      Fair_Ran      := False;
      Fair_Gave_Up  := False;
      Fair_Done     := 0;
      Streak_Yields := 0;
      Shutdown;
      Init (Workers => 1);
      Fair_Ids (0) := Spawn (Fair_Pair_Body'Access);
      Fair_Ids (1) := Spawn (Fair_Pair_Body'Access);
      Unused := Spawn (Streak_Yielder'Access);
      Fair_Ready := True;
      Shutdown;
      Assert (not Fair_Gave_Up,
              "a goroutine in the ring got fewer than"
              & Integer'Image (Streak_Wanted) & " turns in"
              & Integer'Image (Fair_Limit) & " hand-offs through Run_Next");
      Assert (Streak_Yields >= Streak_Wanted,
              "turns the yielder got:" & Natural'Image (Streak_Yields));
   end Test_Ring_Is_Not_Starved_By_A_Pair_In_Run_Next;

   procedure Test_Pinned_Goroutine_Stays_On_Its_Worker
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      --  Outside a goroutine both are no-ops.
      Pin;
      Unpin;

      Park_One_And_Hold_Both (Pins => True);
      --  The other worker is free and the goroutine's own is busy: a
      --  pinned goroutine must wait for its own.
      Release_Other := True;
      Unpark (The_Parked_Goroutine);
      delay 0.05;
      Assert (Move_Second = System.Null_Address,
              "a pinned goroutine resumed while its worker was busy");
      Release_First := True;
      Shutdown;
      Assert (Move_Second = Move_First,
              "a pinned goroutine resumed on another thread");
   end Test_Pinned_Goroutine_Stays_On_Its_Worker;

   procedure Test_Enter_Exit_Syscall_Round_Trip
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Syscall_G : Goroutine_Id;
   begin
      --  Mirrors Test_Park_Unpark_Round_Trip but drives Enter_Syscall
      --  / Exit_Syscall instead of Park / Unpark. The goroutine marks
      --  '1', enters syscall (parks), and only marks '3' after the
      --  test main task has Exit_Syscall'd it. Final sequence "13"
      --  proves both halves of the round-trip.
      --
      --  Workers => 1 is sufficient: the test isn't about distribution.
      --  After the goroutine parks, the only worker is free; main
      --  task drives Exit_Syscall directly.
      Park_Tracker.Reset;
      Shutdown;
      Init (Workers => 1);
      Syscall_G := Spawn (Syscall_Body'Access);

      --  Wait for Mark ('1') — proves the goroutine reached
      --  Enter_Syscall and parked. Same bounded-poll shape as
      --  Test_Park_Unpark_Round_Trip.
      for Attempt in 1 .. 5_000 loop
         exit when Park_Tracker.Sequence = "1";
         delay 0.001;
      end loop;
      Assert (Park_Tracker.Sequence = "1",
              "Syscall_Body did not reach Enter_Syscall before "
              & "timeout; Sequence = '" & Park_Tracker.Sequence & "'");

      Exit_Syscall (Syscall_G);
      Shutdown;
      Assert (Park_Tracker.Sequence = "13",
              "Expected Park_Tracker = '13' (Enter_Syscall + Exit_"
              & "Syscall round-trip), got '" & Park_Tracker.Sequence
              & "'");
   end Test_Enter_Exit_Syscall_Round_Trip;

   procedure Test_Syscall_Doesnt_Stall_Siblings
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Syscall_G : Goroutine_Id;
      Unused_G  : Goroutine_Id;
      --  N_Siblings: how many sibling goroutines we expect to drain
      --  while Syscall_G is parked. Picked at 50 — large enough to
      --  visibly demonstrate sibling progress, small enough to
      --  drain in well under the 5 s poll budget on every CI
      --  runner we contract for.
      N_Siblings : constant := 50;
   begin
      --  Verify gate for sub-item 3e: a goroutine that calls Enter_
      --  Syscall does not stall sibling workers. Because Enter_
      --  Syscall is currently a Park-equivalent, the property holds
      --  trivially under our libco-pinning model — once a goroutine
      --  parks, its worker is free to pick up other work, and any
      --  other workers are independently free anyway. The test still
      --  has value as:
      --
      --    (1) a regression guard — a future Enter_Syscall that
      --        accidentally held its worker (e.g. by busy-waiting
      --        on the helper thread) would surface here as a hung
      --        test or a sibling-counter that didn't advance.
      --    (2) a documented usage shape — the goroutine + helper-
      --        thread + Exit_Syscall sequence here is the same shape
      --        Phase 4's per-syscall I/O wrappers will emit.
      Park_Tracker.Reset;
      Counter := 0;
      Shutdown;
      Init (Workers => 2);

      Syscall_G := Spawn (Syscall_Body'Access);

      --  Wait for the goroutine to enter syscall (mark '1') before
      --  we start counting sibling progress. Without this barrier
      --  the assertion below would race the goroutine's first
      --  Switch_To.
      for Attempt in 1 .. 5_000 loop
         exit when Park_Tracker.Sequence = "1";
         delay 0.001;
      end loop;
      Assert (Park_Tracker.Sequence = "1",
              "Syscall_Body did not enter syscall before timeout; "
              & "Sequence = '" & Park_Tracker.Sequence & "'");

      --  Spawn N_Siblings simple-body goroutines. With Syscall_G
      --  parked and Workers => 2, both workers are eligible to run
      --  these. They must drain to completion within the poll
      --  budget.
      for Iteration in 1 .. N_Siblings loop
         Unused_G := Spawn (Increment_Once'Access);
      end loop;

      for Attempt in 1 .. 5_000 loop
         exit when Counter = N_Siblings;
         delay 0.001;
      end loop;

      --  Snapshot the result, then wake the parked goroutine and reap
      --  BEFORE asserting. An Assert that fires first leaves Syscall_G
      --  parked with nobody to Exit_Syscall it, and the next test's
      --  Shutdown then waits for it forever: one failed assertion here
      --  used to hang the whole suite with no report at all.
      declare
         Drained : constant Atomic_Count := Counter;
      begin
         Exit_Syscall (Syscall_G);
         Shutdown;
         Assert (Drained = N_Siblings,
                 "Sibling goroutines did not drain while Syscall_G "
                 & "was parked; Counter =" & Drained'Image
                 & ", expected" & N_Siblings'Image);
      end;
      Assert (Park_Tracker.Sequence = "13",
              "Syscall_G did not complete its post-Exit_Syscall "
              & "marker; Sequence = '" & Park_Tracker.Sequence & "'");
   end Test_Syscall_Doesnt_Stall_Siblings;

   procedure Test_Multi_Worker_Increments_Are_Exact
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Unused_G : Goroutine_Id;
      --  Regression guard for the lost-update suite hang (see Counter):
      --  with a plain `Counter := @ + 1`, workers running
      --  Increment_Once at the same moment drop increments, which is
      --  what stranded Test_Syscall_Doesnt_Stall_Siblings at 49 of 50.
      --  Eight goroutines each bumping 10000 times on four workers make
      --  concurrent bumps the common case, so a non-atomic
      --  Increment_Once fails here, loudly, instead of as a rare hang.
      N_Spawns : constant := 8;
      Expected : constant := N_Spawns * Bumps_Per_Body;
   begin
      Counter := 0;
      Shutdown;
      Init (Workers => 4);
      for Iteration in 1 .. N_Spawns loop
         Unused_G := Spawn (Increment_Many'Access);
      end loop;
      Shutdown;
      Assert (Counter = Expected,
              "Expected Counter =" & Expected'Image & " after"
              & N_Spawns'Image & " goroutines of" & Bumps_Per_Body'Image
              & " concurrent Increment_Once, got" & Counter'Image);
   end Test_Multi_Worker_Increments_Are_Exact;

   procedure Test_Goroutine_Body_That_Raises_Is_Reaped_Cleanly
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Unused_G : Goroutine_Id;
   begin
      --  The contract under test: Goroutine_Trampoline catches Ada
      --  exceptions raised from the user body so they don't propagate
      --  across the libco C-convention boundary, reports them the way
      --  Go does (no handler installed: Gada.Core.Process.Unhandled,
      --  "panic: runtime error: ..." and exit 2 — here the recording
      --  exit seam, which returns by raising), AND still sets
      --  State => DONE when the report returns, so the worker reaps
      --  the cothread. Observable consequences:
      --
      --    (1) the exit status Go uses for a panic, 2, was requested;
      --    (2) Shutdown returns rather than hanging on Drain (which
      --        would happen if the worker died at the unexpected-
      --        RUNNING-state Program_Error arm without a balancing
      --        Worker_Stopped);
      --    (3) a follow-up goroutine on the same Init still runs to
      --        completion — proves the worker is alive after the
      --        raising body, not just "didn't deadlock once."
      Counter := 0;
      Last_Exit_Code := -1;
      Shutdown;
      Set_Unhandled_Handler (null);
      Gada.Core.Process.Set_Exit_Handler (Record_Exit'Access);
      Init (Workers => 1);
      Unused_G := Spawn (Body_That_Raises'Access);

      --  Wait for the raising body to actually fire and be reaped.
      --  Without a follow-up Spawn we'd race Shutdown against the
      --  trampoline's State := DONE write; with a counted follow-up
      --  we wait deterministically on Counter rather than on time.
      Unused_G := Spawn (Increment_Once'Access);
      Shutdown;
      Gada.Core.Process.Set_Exit_Handler (null);
      Assert (Last_Exit_Code = Gada.Core.Process.Panic_Exit_Status,
              "a goroutine's unrecovered exception must end the "
              & "process with status 2 (Go), got" & Last_Exit_Code'Image);
      Assert (Counter = 1,
              "Follow-up goroutine did not run after a raising body; "
              & "Counter =" & Counter'Image
              & " (expected 1) — trampoline likely killed the worker "
              & "rather than reaping the raised goroutine cleanly");
   end Test_Goroutine_Body_That_Raises_Is_Reaped_Cleanly;

   procedure Test_Unhandled_Handler_Sees_Goroutine_Exception
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Unused_G : Goroutine_Id;
   begin
      --  An installed handler gets the body's own occurrence; one that
      --  raises in turn is contained (nothing reaches libco) and the
      --  goroutine is still reaped.
      Shutdown;
      for Raises in Boolean loop
         Handler_Saw := 0;
         Handler_Len := 0;
         Handler_Raises := Raises;
         Counter := 0;
         Set_Unhandled_Handler (Record_Unhandled'Access);
         Init (Workers => 1);
         Unused_G := Spawn (Body_That_Raises'Access);
         Unused_G := Spawn (Increment_Once'Access);
         Shutdown;
         Set_Unhandled_Handler (null);
         Assert (Handler_Saw = 1,
                 "handler calls:" & Handler_Saw'Image & " (want 1)");
         Assert (Handler_Name (1 .. Handler_Len) = "CONSTRAINT_ERROR",
                 "handler saw " & Handler_Name (1 .. Handler_Len));
         Assert (Counter = 1, "worker survives the handler");
      end loop;
      Handler_Raises := False;
   end Test_Unhandled_Handler_Sees_Goroutine_Exception;

   procedure Test_Goroutine_Panic_Exits_Through_Panic_Instance
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Unused_G : Goroutine_Id;
   begin
      --  What a transpiled program installs: the panic instance's
      --  Goroutine_Exit reports the goroutine's pending Go panic
      --  ("panic: 7") and exits 2, as main's crash handler does.
      Counter := 0;
      Last_Exit_Code := -1;
      Shutdown;
      Set_Unhandled_Handler (Int_Panic.Goroutine_Exit'Access);
      Gada.Core.Process.Set_Exit_Handler (Record_Exit'Access);
      Token_Seen := -1;
      Init (Workers => 1);
      Unused_G := Spawn (Token_Probe_Body'Access);
      Unused_G := Spawn (Body_That_Panics'Access);
      Unused_G := Spawn (Increment_Once'Access);
      Shutdown;
      Gada.Core.Process.Set_Exit_Handler (null);
      Set_Unhandled_Handler (null);
      Assert (Token_Seen = 0,
              "a fresh goroutine's recover token is 0, got"
              & Token_Seen'Image);
      Assert (Last_Exit_Code = Gada.Core.Process.Panic_Exit_Status,
              "an unrecovered goroutine panic exits 2, got"
              & Last_Exit_Code'Image);
      Assert (Counter = 1, "worker survives the reported panic");
   end Test_Goroutine_Panic_Exits_Through_Panic_Instance;

   procedure Test_Panic_Isolation_Across_Goroutines
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Unused_G : Goroutine_Id;
   begin
      --  The promotion's headline property: panic state partitions by
      --  *goroutine*, not by OS thread or process. 100 goroutines on a
      --  4-worker pool each Do_Panic their own Id, Yield (interleaving
      --  sibling pushes on the shared worker), then Recover; every one
      --  must get its own Id back. A process-global stack, or a TLS
      --  slot shared across the goroutines multiplexed onto a worker,
      --  fails here — that is exactly the multiplexing hazard the
      --  promotion closes.
      Panic_Ledger.Reset;
      Shutdown;
      Init (Workers => 4);
      for K in 1 .. Panic_Goroutines loop
         Unused_G := Spawn (Panic_Isolation_Body'Access);
      end loop;
      Shutdown;
      Assert (Panic_Ledger.Marked = Panic_Goroutines,
              "Expected all" & Panic_Goroutines'Image
              & " panicking goroutines to run and record, got"
              & Panic_Ledger.Marked'Image);
      Assert (Panic_Ledger.All_Isolated,
              "Some goroutine's Recover returned another goroutine's "
              & "panic value — panic state is NOT per-goroutine "
              & "(shared/global or TLS stack regression)");
   end Test_Panic_Isolation_Across_Goroutines;

   procedure Test_Panic_Main_Fallback
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Got    : Integer := -1;
      Caught : Boolean := False;
   begin
      --  Outside any goroutine, Get/Set_Local_Storage route to the
      --  scheduler's Main_Local_Storage global, and Do_Panic / Recover
      --  must work there exactly as in the v1 single-threaded runtime
      --  (this is what keeps panic_suite green post-promotion).
      Assert (Current = No_Goroutine,
              "precondition: this test runs outside any goroutine");
      begin
         Int_Panic.Do_Panic (42);
      exception
         when Int_Panic.Panicking =>
            Caught := True;
            Got := Int_Panic.Recover;
      end;
      Assert (Caught, "Panicking should be raised from main context");
      Assert (Got = 42,
              "main-context Do_Panic/Recover must round-trip via "
              & "Main_Local_Storage, got" & Got'Image);
      Assert (not Int_Panic.Is_Panicking,
              "panic state must be cleared after main-context Recover");
      --  Do_Panic allocated the state behind the main fallback slot,
      --  so the slot the scheduler reports for main context is now set.
      Assert (Get_Local_Storage /= System.Null_Address,
              "main-context Do_Panic should have populated "
              & "Main_Local_Storage");
   end Test_Panic_Main_Fallback;

   procedure Test_Closure_Roundtrip_Across_Goroutines
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Unused_G : Goroutine_Id;
   begin
      --  Spawn 100 goroutines, each carrying a distinct heap-allocated
      --  (A => K, B => K * 1000) closure. Every worker reads its own
      --  payload back through Closure (Current); the per-spawn pointer
      --  is the only channel for the data (bodies take no parameters).
      --  All_Correct holds iff no spawn observed another's payload.
      Closure_Ledger.Reset;
      Shutdown;
      Init (Workers => 4);
      for K in 1 .. Closure_Goroutines loop
         declare
            P : constant Arg_Pair_Access :=
              new Arg_Pair'(A => K, B => K * 1000);
         begin
            Unused_G := Spawn (Closure_Worker'Access, To_Address (P));
         end;
      end loop;
      Shutdown;
      Assert (Closure_Ledger.Marked = Closure_Goroutines,
              "Expected all" & Closure_Goroutines'Image
              & " closure-carrying goroutines to run, got"
              & Closure_Ledger.Marked'Image);
      Assert (Closure_Ledger.All_Correct,
              "A goroutine read a closure payload that was not its own — "
              & "Spawn's per-spawn closure pointer cross-contaminated");
   end Test_Closure_Roundtrip_Across_Goroutines;

   procedure Test_Closure_Of_No_Goroutine_Is_Null
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      Assert (Closure (No_Goroutine) = System.Null_Address,
              "Closure (No_Goroutine) must be Null_Address so generated "
              & "Go_Worker code can call Closure (Current) blind");
   end Test_Closure_Of_No_Goroutine_Is_Null;

   --  Wait (bounded) for Spinner_Body to finish, then report.
   procedure Await_Spinner (What : String);
   procedure Await_Spinner (What : String) is
   begin
      for Attempt in 1 .. 5_000 loop
         exit when Spin_Done;
         delay 0.001;
      end loop;
      Assert (Spin_Done, What & ": spinner never finished");
      Assert (not Spin_Gave_Up,
              What & ": the yield-looping spinner ran for"
              & Ada.Real_Time.To_Duration (Spin_Limit)'Image
              & " s without the releasing goroutine getting a turn");
   end Await_Spinner;

   procedure Reset_Spin_State;
   procedure Reset_Spin_State is
   begin
      Spin_Release := False;
      Spin_Started := False;
      Spin_Gave_Up := False;
      Spin_Done := False;
      Parker_Reached := False;
   end Reset_Spin_State;

   procedure Test_Yield_Loop_Runs_Unparked_Goroutine
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Unused_G : Goroutine_Id;
   begin
      --  One worker: the parker runs first and parks; then the
      --  spinner yield-loops, so the worker's Local list is never
      --  empty. Main Unparks the parker into the global queue. The
      --  worker used to drain Local only, never Pop, so the parker
      --  starved and the spinner spun forever.
      Reset_Spin_State;
      Shutdown;
      Init (Workers => 1);
      The_Parker := Spawn (Park_Then_Release_Body'Access);
      for Attempt in 1 .. 1_000 loop
         exit when Parker_Reached;
         delay 0.001;
      end loop;
      Assert (Parker_Reached, "parker goroutine did not run");

      Unused_G := Spawn (Spinner_Body'Access);
      for Attempt in 1 .. 1_000 loop
         exit when Spin_Started;
         delay 0.001;
      end loop;
      Assert (Spin_Started, "spinner goroutine did not start");

      Unpark (The_Parker);
      Await_Spinner ("unparked goroutine");
      Shutdown;
   end Test_Yield_Loop_Runs_Unparked_Goroutine;

   procedure Test_Yield_Loop_Runs_Fresh_Spawn
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Unused_G : Goroutine_Id;
   begin
      --  One worker, busy with a yield-looping spinner: a goroutine
      --  spawned now lands in the shared Items queue, which the
      --  worker used to consult only once Local was empty.
      Reset_Spin_State;
      Shutdown;
      Init (Workers => 1);
      Unused_G := Spawn (Spinner_Body'Access);
      for Attempt in 1 .. 1_000 loop
         exit when Spin_Started;
         delay 0.001;
      end loop;
      Assert (Spin_Started, "spinner goroutine did not start");

      Unused_G := Spawn (Release_Body'Access);
      Await_Spinner ("freshly spawned goroutine");
      Shutdown;
   end Test_Yield_Loop_Runs_Fresh_Spawn;

   procedure Test_Parked_Goroutine_Stack_Is_Scanned
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Holder, Witness : Goroutine_Id;
      Was_Parked      : Boolean;
      Kept            : Natural := 0;
      pragma Unreferenced (Witness);
   begin
      Holder_Ready := False;
      Holder_Parked := False;
      Holder_Intact := 0;
      Shutdown;
      Init (Workers => 1);
      Holder := Spawn (Hold_And_Park'Access);
      Witness := Spawn (Witness_Parked'Access);
      for Attempt in 1 .. 5_000 loop
         exit when Holder_Parked;
         delay 0.001;
      end loop;
      Was_Parked := Holder_Parked;
      Gada.Core.Memory.Collect;
      Kept := N_Cells - Collected_Count (Holder_Refs);
      if Holder_Ready then
         Unpark (Holder);
      end if;
      Shutdown;
      Assert (Was_Parked,
              "the holder goroutine did not park within 5 s");
      Assert (Kept = N_Cells and then Holder_Intact = N_Cells,
              "cells only on a parked goroutine's stack: kept"
              & Kept'Image & ", intact" & Holder_Intact'Image
              & " of" & N_Cells'Image);
   end Test_Parked_Goroutine_Stack_Is_Scanned;

   procedure Test_Pending_Spawn_Payload_Is_Scanned
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Blocker, Pending : Goroutine_Id;
      Was_Blocked      : Boolean;
      Started_Early    : Boolean;
      Kept             : Natural;
      pragma Unreferenced (Blocker, Pending);
   begin
      Blocker_Running := False;
      Blocker_Release := False;
      Payload_Ran := False;
      Payload_Intact := 0;
      Shutdown;
      Init (Workers => 1);
      Blocker := Spawn (Blocker_Body'Access);
      for Attempt in 1 .. 5_000 loop
         exit when Blocker_Running;
         delay 0.001;
      end loop;
      Was_Blocked := Blocker_Running;
      Pending := Spawn_Payload;
      Gada.Core.Memory.Collect;
      Kept := N_Cells - Collected_Count (Payload_Refs);
      Started_Early := Payload_Ran;
      Blocker_Release := True;
      Shutdown;
      Assert (Was_Blocked and then not Started_Early,
              "the payload goroutine must still be queued when the"
              & " collection runs (blocker running:" & Was_Blocked'Image
              & ", payload already ran:" & Started_Early'Image & ")");
      Assert (Payload_Ran,
              "the payload goroutine never ran");
      Assert (Kept = N_Cells and then Payload_Intact = N_Cells,
              "cells only in a pending goroutine's payload: kept"
              & Kept'Image & ", intact" & Payload_Intact'Image
              & " of" & N_Cells'Image);
   end Test_Pending_Spawn_Payload_Is_Scanned;

   procedure Test_Goroutine_Secondary_Stack_Is_Scanned
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      G1, G2 : Goroutine_Id;
      pragma Unreferenced (G1, G2);
   begin
      Sec_Lost_Parked := Natural'Last;
      Sec_Lost_Running := Natural'Last;
      Sec_Intact := 0;
      --  One worker: the collector goroutine runs while the holder is
      --  yielded, and only then.
      Init (Workers => 1);
      G1 := Spawn (Sec_Holder_Body'Access);
      G2 := Spawn (Sec_Collector_Body'Access);
      Shutdown;
      Assert (Sec_Lost_Parked = 0 and then Sec_Lost_Running = 0
                and then Sec_Intact = Small_List + Big_List,
              "cells on a goroutine's secondary stack: lost"
              & Sec_Lost_Parked'Image & " while parked,"
              & Sec_Lost_Running'Image & " while running, intact"
              & Sec_Intact'Image);
   end Test_Goroutine_Secondary_Stack_Is_Scanned;

   procedure Test_Goroutines_Do_Not_Share_A_Secondary_Stack
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      Text_Seq := 0;
      Text_Done := 0;
      Text_Bad := 0;
      Init (Workers => 1);
      for I in 1 .. Text_Goroutines loop
         declare
            G : constant Goroutine_Id := Spawn (Text_Body'Access);
            pragma Unreferenced (G);
         begin
            null;
         end;
      end loop;
      Shutdown;
      Assert (Text_Done = Text_Goroutines and then Text_Bad = 0,
              "finished" & Text_Done'Image & " of" & Text_Goroutines'Image
              & " goroutines," & Text_Bad'Image & " corrupted strings");
   end Test_Goroutines_Do_Not_Share_A_Secondary_Stack;

   --  Spawning must not allocate from libgc, which could start a
   --  collection on the spawning thread and abort the process
   --  ("Collecting from unknown thread") when that thread is not
   --  registered.
   procedure Test_Spawn_From_Plain_Task_Under_Collection
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      use type System.Storage_Elements.Storage_Count;
      Quiet_Spawns  : constant := 100;
      Batches       : constant := 4;
      Batch_Spawns  : constant := 1_000;
      Finished      : Boolean := False with Atomic;
      Was_Known     : Boolean := True;
      Garbage       : System.Address;
      pragma Unreferenced (Garbage);
      Before, After : System.Storage_Elements.Storage_Count;

      procedure Spawn_Spinners (N : Positive);
      procedure Spawn_Spinners (N : Positive) is
      begin
         for I in 1 .. N loop
            declare
               G : constant Goroutine_Id := Spawn (Spawned_Body'Access);
               pragma Unreferenced (G);
            begin
               null;
            end;
         end loop;
      end Spawn_Spinners;

      task Spawner is
         entry Quiet;
         entry Go;
      end Spawner;

      task body Spawner is
      begin
         accept Quiet do
            Was_Known := Gada.Core.Memory.Is_Thread_Registered;
            Spawn_Spinners (Quiet_Spawns);
         end Quiet;
         accept Go;
         for Batch in 1 .. Batches loop
            Spawned_Release := False;
            Spawn_Spinners (Batch_Spawns);
            Spawned_Release := True;
            while Live_Goroutines > 0 loop
               delay 0.001;
            end loop;
         end loop;
         Finished := True;
      exception
         when others =>
            Spawned_Release := True;
            Finished := True;
            raise;
      end Spawner;
   begin
      Spawned_Release := False;
      Init (Workers => 4);
      Before := Gada.Core.Memory.Total_Bytes_Allocated;
      Spawner.Quiet;
      After := Gada.Core.Memory.Total_Bytes_Allocated;
      Spawned_Release := True;
      Spawner.Go;
      while not Finished loop
         for I in 1 .. 100 loop
            Garbage := Gada.Core.Memory.Allocate (100);
         end loop;
      end loop;
      Shutdown;
      Assert (not Was_Known and then After = Before,
              "Spawn from a plain task allocated"
              & System.Storage_Elements.Storage_Count'Image (After - Before)
              & " bytes from libgc (task registered: "
              & Was_Known'Image & ")");
   end Test_Spawn_From_Plain_Task_Under_Collection;

   procedure Test_Worker_Allocation_Stress_Under_Collection
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      use type Ada.Real_Time.Time;
      Unused_G : Goroutine_Id;
      Deadline : constant Ada.Real_Time.Time :=
        Ada.Real_Time.Clock + Ada.Real_Time.Seconds (60);
   begin
      Stress_Seq := 0;
      Stress_Done := 0;
      Stress_Bad := 0;
      Shutdown;
      Init (Workers => 4);
      for K in 1 .. Stress_Goroutines loop
         Unused_G := Spawn (Stress_Body'Access);
      end loop;
      while Stress_Done < Stress_Goroutines
        and then Ada.Real_Time.Clock < Deadline
      loop
         Gada.Core.Memory.Collect;
         delay 0.001;
      end loop;
      Shutdown;
      Assert (Stress_Done = Stress_Goroutines,
              "only" & Stress_Done'Image & " of" & Stress_Goroutines'Image
              & " stress goroutines finished");
      Assert (Stress_Bad = 0,
              Stress_Bad'Image & " list nodes were collected or overwritten"
              & " while a goroutine still held them");
   end Test_Worker_Allocation_Stress_Under_Collection;

end Scheduler_Suite;
