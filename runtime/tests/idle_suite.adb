with Ada.Real_Time;    use Ada.Real_Time;
with AUnit.Assertions; use AUnit.Assertions;
with Interfaces;       use Interfaces;
with Interfaces.C;
with System;

with Gada.Async.Atomics; use Gada.Async.Atomics;
with Gada.Async.Futex;
with Gada.Async.Idle;
with Gada.Async.Locks;
with Gada.Async.Park_Word;

package body Idle_Suite is

   package Futex renames Gada.Async.Futex;
   package Idle  renames Gada.Async.Idle;
   package Locks renames Gada.Async.Locks;
   package Park  renames Gada.Async.Park_Word;

   Millisecond_Ns : constant := 1_000_000;

   --  Long enough to tell a wait from no wait, short enough to keep
   --  the suite quick.
   Short_Wait_Ns : constant Integer_64 := 20 * Millisecond_Ns;
   Short_Wait    : constant Time_Span := Milliseconds (20);

   --  A wait may end early for no reason (Futex.Wait says so), so a
   --  test of "it waits" asks again until most of the time has gone.
   Most_Of_It : constant Time_Span := Milliseconds (15);

   ----------------------------------------------------------------
   --  Futex
   ----------------------------------------------------------------

   procedure Test_Wait_Returns_When_Word_Differs
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Word : aliased Unsigned_32 := 5;
   begin
      --  Would hang if the comparison were not made.
      Futex.Wait (Word'Address, 4, Futex.Forever);
      Futex.Wait (Word'Address, 4, Short_Wait_Ns);
      Assert (True, "Wait returns when the word is not the expected value");
   end Test_Wait_Returns_When_Word_Differs;

   procedure Test_Wait_Times_Out
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Word  : aliased Unsigned_32 := 0;
      Start : Time := Clock;
   begin
      loop
         Futex.Wait (Word'Address, 0, Short_Wait_Ns);
         exit when Clock - Start >= Most_Of_It;
      end loop;
      Assert (Clock - Start < Seconds (5), "the wait ended with its timeout");

      Start := Clock;
      Futex.Wait (Word'Address, 0, 0);
      Assert (Clock - Start < Most_Of_It, "a timeout of zero does not wait");
   end Test_Wait_Times_Out;

   --  Shared by the tasks below: they sleep while it is 0.
   Signal : aliased Unsigned_32 := 0;

   procedure Test_Wake_Ends_A_Wait
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);

      task type Sleeper;

      task body Sleeper is
      begin
         while Load_4 (Signal'Address, Seq_Cst) = 0 loop
            Futex.Wait (Signal'Address, 0, Futex.Forever);
         end loop;
      end Sleeper;
   begin
      Store_4 (Signal'Address, 0, Seq_Cst);
      declare
         One : Sleeper;
         pragma Unreferenced (One);
      begin
         delay To_Duration (Short_Wait);   --  let it reach the wait
         Store_4 (Signal'Address, 1, Seq_Cst);
         Futex.Wake_One (Signal'Address);
      end;   --  returns only when the sleeper has ended

      Store_4 (Signal'Address, 0, Seq_Cst);
      declare
         Several : array (1 .. 3) of Sleeper;
         pragma Unreferenced (Several);
      begin
         delay To_Duration (Short_Wait);
         Store_4 (Signal'Address, 1, Seq_Cst);
         Futex.Wake_All (Signal'Address);
      end;
      Assert (True, "Wake_One and Wake_All end a wait");
   end Test_Wake_Ends_A_Wait;

   --  The version for platforms without a futex, which every platform
   --  compiles; see gada_async_futex.c.
   procedure Portable_Wait
     (Word       : System.Address;
      Expected   : Unsigned_32;
      Timeout_Ns : Integer_64)
     with Import, Convention => C,
          External_Name => "gada_futex_wait_portable";

   procedure Portable_Wake (Word : System.Address)
     with Import, Convention => C,
          External_Name => "gada_futex_wake_portable";

   procedure Test_Portable_Futex
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);

      task type Sleeper;

      task body Sleeper is
      begin
         while Load_4 (Signal'Address, Seq_Cst) = 0 loop
            Portable_Wait (Signal'Address, 0, Futex.Forever);
         end loop;
      end Sleeper;

      Word  : aliased Unsigned_32 := 5;
      Start : Time;
   begin
      Portable_Wait (Word'Address, 4, Futex.Forever);

      Word := 0;
      Start := Clock;
      loop
         Portable_Wait (Word'Address, 0, Short_Wait_Ns);
         exit when Clock - Start >= Most_Of_It;
      end loop;
      Assert (Clock - Start < Seconds (5), "the wait ended with its timeout");

      Store_4 (Signal'Address, 0, Seq_Cst);
      declare
         Several : array (1 .. 2) of Sleeper;
         pragma Unreferenced (Several);
      begin
         delay To_Duration (Short_Wait);
         Store_4 (Signal'Address, 1, Seq_Cst);
         Portable_Wake (Signal'Address);
      end;
      Assert (True, "the portable wake ends every wait on the word");
   end Test_Portable_Futex;

   type Timespec is record
      Sec  : Interfaces.C.long;
      Nsec : Interfaces.C.long;
   end record
     with Convention => C;

   procedure Add_Ns (T : in out Timespec; Ns : Integer_64)
     with Import, Convention => C, External_Name => "gada_futex_add_ns";

   procedure Test_Deadline_Arithmetic
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      use type Interfaces.C.long;
      At_Time : Timespec := (Sec => 10, Nsec => 900_000_000);
   begin
      Add_Ns (At_Time, 250_000_000);
      Assert (At_Time.Sec = 11 and then At_Time.Nsec = 150_000_000,
              "nanoseconds carry into seconds");
      Add_Ns (At_Time, 2_000_000_001);
      Assert (At_Time.Sec = 13 and then At_Time.Nsec = 150_000_001,
              "whole seconds are added as seconds");
      Add_Ns (At_Time, 0);
      Assert (At_Time.Sec = 13 and then At_Time.Nsec = 150_000_001,
              "adding nothing changes nothing");
   end Test_Deadline_Arithmetic;

   ----------------------------------------------------------------
   --  Locks
   ----------------------------------------------------------------

   The_Lock : Locks.Lock;
   Guarded  : Natural := 0;   --  plain on purpose

   procedure Test_Lock_Excludes
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Tasks : constant := 4;
      Turns : constant := 20_000;

      task type Adder;

      task body Adder is
      begin
         for I in 1 .. Turns loop
            Locks.Acquire (The_Lock);
            Guarded := Guarded + 1;
            Locks.Release (The_Lock);
         end loop;
      end Adder;
   begin
      Locks.Reset (The_Lock);
      Guarded := 0;
      declare
         Pool : array (1 .. Tasks) of Adder;
         pragma Unreferenced (Pool);
      begin
         null;
      end;
      Assert (Guarded = Tasks * Turns,
              "no update was lost:" & Guarded'Image);
   end Test_Lock_Excludes;

   Got_In : aliased Unsigned_32 := 0;

   procedure Test_Lock_Waiter_Is_Woken
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);

      task type Waiter;

      task body Waiter is
      begin
         Locks.Acquire (The_Lock);
         Store_4 (Got_In'Address, 1, Seq_Cst);
         Locks.Release (The_Lock);
      end Waiter;
   begin
      Locks.Reset (The_Lock);
      Store_4 (Got_In'Address, 0, Seq_Cst);
      Locks.Acquire (The_Lock);
      declare
         One : Waiter;
         pragma Unreferenced (One);
      begin
         delay To_Duration (Short_Wait);   --  let it go to sleep
         Assert (Load_4 (Got_In'Address, Seq_Cst) = 0,
                 "the lock keeps a second thread out");
         Locks.Release (The_Lock);
      end;   --  returns only if the waiter was woken
      Assert (Load_4 (Got_In'Address, Seq_Cst) = 1,
              "the waiter got the lock after the release");
   end Test_Lock_Waiter_Is_Woken;

   ----------------------------------------------------------------
   --  Park word
   ----------------------------------------------------------------

   procedure Test_Park_Then_Unpark
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      W : Park.Word;
   begin
      Park.Reset (W);
      Assert (Park.Begin_Park (W), "nothing owed: the goroutine switches");
      Assert (Park.Commit_Park (W), "no Unpark came: the park is committed");
      Assert (Park.Unpark (W), "a parked goroutine is the waker's to queue");
      Assert (Park.Begin_Park (W), "and the word is ready for the next park");
   end Test_Park_Then_Unpark;

   procedure Test_Unpark_Before_Park
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      W : Park.Word;
   begin
      Park.Reset (W);
      Assert (not Park.Unpark (W), "not parked: nothing to queue");
      Assert (not Park.Unpark (W), "a second early Unpark is absorbed");
      Assert (not Park.Begin_Park (W),
              "the wake-up was kept: Park returns at once");
      Assert (Park.Begin_Park (W), "and was kept once only");
   end Test_Unpark_Before_Park;

   procedure Test_Unpark_During_The_Switch
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      W : Park.Word;
   begin
      Park.Reset (W);
      Assert (Park.Begin_Park (W), "the goroutine starts to park");
      Assert (not Park.Unpark (W),
              "its context is not saved yet: the waker must not queue it");
      Assert (not Park.Commit_Park (W),
              "the worker learns of the Unpark and queues it itself");
      Assert (Park.Begin_Park (W) and then Park.Commit_Park (W),
              "after which the word is Empty again");
      Assert (Park.Unpark (W), "and a later Unpark finds it parked");
   end Test_Unpark_During_The_Switch;

   ----------------------------------------------------------------
   --  Idle protocol
   ----------------------------------------------------------------

   S : Idle.State;

   procedure Expect (Idle_Now, Searching_Now : Unsigned_32; What : String);

   procedure Expect (Idle_Now, Searching_Now : Unsigned_32; What : String) is
   begin
      Assert (Idle.Idle_Count (S) = Idle_Now
                and then Idle.Searching_Count (S) = Searching_Now,
              What & ": idle" & Idle.Idle_Count (S)'Image
              & ", searching" & Idle.Searching_Count (S)'Image
              & "; expected" & Idle_Now'Image & " and" & Searching_Now'Image);
   end Expect;

   procedure Test_Searcher_Limit
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      Idle.Reset (S, Workers => 4);
      Expect (0, 0, "after Reset");
      Assert (Idle.Try_Search (S), "the first searcher of four busy workers");
      Assert (Idle.Try_Search (S), "the second");
      Assert (not Idle.Try_Search (S),
              "no third: searchers would be more than half the busy");
      Expect (0, 2, "two searchers");

      --  Idle workers are not busy ones.
      Idle.Reset (S, Workers => 4);
      Idle.Prepare_Sleep (S, 1, Searching => False);
      Idle.Prepare_Sleep (S, 2, Searching => False);
      Assert (Idle.Try_Search (S), "one searcher for two busy workers");
      Assert (not Idle.Try_Search (S), "not two");
   end Test_Searcher_Limit;

   procedure Test_Last_Searcher_Is_Told
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      Idle.Reset (S, Workers => 4);
      Assert (Idle.Try_Search (S) and then Idle.Try_Search (S), "two search");
      Assert (not Idle.Found_Work (S), "one of two stops: not the last");
      Assert (Idle.Found_Work (S), "the other stops: it was the last");
      Expect (0, 0, "nobody searches");
   end Test_Last_Searcher_Is_Told;

   procedure Test_Prepare_And_Cancel
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      Idle.Reset (S, Workers => 2);
      Assert (Idle.Try_Search (S), "worker 1 searches");
      Idle.Prepare_Sleep (S, 1, Searching => True);
      Expect (1, 0, "listed, and no longer a searcher");
      Idle.Cancel_Sleep (S, 1);
      Expect (0, 1, "its second look found work: a searcher again");

      --  The same two outcomes through Sleep_Unless.
      Idle.Reset (S, Workers => 2);
      Idle.Prepare_Sleep (S, 1, Searching => False);
      Assert (Idle.Sleep_Unless (S, 1, Stay => True,
                                 Timeout_Ns => Futex.Forever),
              "work was seen: no sleep, and a searcher");
      Expect (0, 1, "after Sleep_Unless that stayed up");
      Idle.Prepare_Sleep (S, 1, Searching => True);
      Assert (not Idle.Sleep_Unless (S, 1, Stay => False,
                                     Timeout_Ns => Short_Wait_Ns),
              "no work seen: it sleeps, here until its timeout");
      Expect (0, 0, "after Sleep_Unless that slept");
   end Test_Prepare_And_Cancel;

   procedure Test_Wake_One_Claims_A_Sleeper
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      Idle.Reset (S, Workers => 2);
      Idle.Wake_One (S);
      Expect (0, 0, "nobody to wake");

      Idle.Prepare_Sleep (S, 1, Searching => False);
      Idle.Wake_One (S);
      Expect (0, 1, "the sleeper is claimed as the searcher");
      Assert (Idle.Sleep (S, 1, Futex.Forever),
              "so its Sleep returns at once, woken");
      Idle.Cancel_Sleep (S, 1);
      Expect (0, 1, "Cancel_Sleep after a claim counts it once only");
   end Test_Wake_One_Claims_A_Sleeper;

   procedure Test_Wake_One_Leaves_Sleepers_When_Somebody_Searches
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      Idle.Reset (S, Workers => 3);
      Assert (Idle.Try_Search (S), "worker 3 searches");
      Idle.Prepare_Sleep (S, 1, Searching => False);
      Idle.Wake_One (S);
      Expect (1, 1, "one searcher is enough");
   end Test_Wake_One_Leaves_Sleepers_When_Somebody_Searches;

   procedure Test_Sleep_Times_Out
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      Idle.Reset (S, Workers => 2);
      Idle.Prepare_Sleep (S, 1, Searching => False);
      Assert (not Idle.Sleep (S, 1, Short_Wait_Ns),
              "nobody woke it: Sleep reports that");
      Expect (0, 0, "and it took itself off the list, not as a searcher");
   end Test_Sleep_Times_Out;

   procedure Test_Wake_Of_One_Worker
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      Idle.Reset (S, Workers => 3);
      Idle.Prepare_Sleep (S, 1, Searching => False);
      Idle.Prepare_Sleep (S, 2, Searching => False);
      Idle.Prepare_Sleep (S, 3, Searching => False);
      --  The list is 3, 2, 1: take its middle, its tail, its head.
      Idle.Wake (S, 2);
      Expect (2, 1, "worker 2 woken");
      Assert (Idle.Sleep (S, 2, Futex.Forever), "it is awake");
      Idle.Wake (S, 2);
      Expect (2, 1, "waking a worker that is awake does nothing");
      Idle.Wake (S, 1);
      Idle.Wake (S, 3);
      Expect (0, 3, "the other two woken");
      Assert (Idle.Sleep (S, 1, Futex.Forever)
                and then Idle.Sleep (S, 3, Futex.Forever),
              "they are awake");
   end Test_Wake_Of_One_Worker;

   procedure Test_Wake_All
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      Idle.Reset (S, Workers => 3);
      for W in Idle.Worker_Id range 1 .. 3 loop
         Idle.Prepare_Sleep (S, W, Searching => False);
      end loop;
      Idle.Wake_All (S);
      Expect (0, 3, "everybody is awake");
      for W in Idle.Worker_Id range 1 .. 3 loop
         Assert (Idle.Sleep (S, W, Futex.Forever), "worker" & W'Image);
      end loop;
   end Test_Wake_All;

   Woken : aliased Unsigned_32 := 0;

   procedure Test_Sleeping_Worker_Is_Woken
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);

      task type Worker;

      task body Worker is
      begin
         Idle.Prepare_Sleep (S, 1, Searching => False);
         if Idle.Sleep (S, 1, Futex.Forever) then
            Store_4 (Woken'Address, 1, Seq_Cst);
         end if;
      end Worker;
   begin
      Idle.Reset (S, Workers => 2);
      Store_4 (Woken'Address, 0, Seq_Cst);
      declare
         One : Worker;
         pragma Unreferenced (One);
      begin
         while Idle.Idle_Count (S) = 0 loop
            delay 0.001;
         end loop;
         delay To_Duration (Short_Wait);   --  let it reach the wait
         Assert (Load_4 (Woken'Address, Seq_Cst) = 0, "it sleeps");
         Idle.Wake_One (S);
      end;   --  returns only if the worker woke
      Assert (Load_4 (Woken'Address, Seq_Cst) = 1, "Sleep said it was woken");
      Expect (0, 1, "and it is the searcher");
   end Test_Sleeping_Worker_Is_Woken;

   ----------------------------------------------------------------

   overriding function Name
     (T : Idle_Test) return AUnit.Message_String is
     (AUnit.Format ("Gada.Async.Idle suite (PKG=async.idle)"));

   overriding procedure Register_Tests (T : in out Idle_Test) is
      use AUnit.Test_Cases.Registration;
   begin
      Register_Routine
        (T, Test_Wait_Returns_When_Word_Differs'Access,
         "futex: no wait when the word differs");
      Register_Routine
        (T, Test_Wait_Times_Out'Access, "futex: a wait times out");
      Register_Routine
        (T, Test_Wake_Ends_A_Wait'Access, "futex: a wake ends a wait");
      Register_Routine
        (T, Test_Portable_Futex'Access, "futex: the portable version");
      Register_Routine
        (T, Test_Deadline_Arithmetic'Access, "futex: deadline arithmetic");
      Register_Routine
        (T, Test_Lock_Excludes'Access, "lock: no update is lost");
      Register_Routine
        (T, Test_Lock_Waiter_Is_Woken'Access, "lock: a waiter is woken");
      Register_Routine
        (T, Test_Park_Then_Unpark'Access, "park word: park, then unpark");
      Register_Routine
        (T, Test_Unpark_Before_Park'Access,
         "park word: an early unpark is kept, once");
      Register_Routine
        (T, Test_Unpark_During_The_Switch'Access,
         "park word: an unpark during the switch goes to the worker");
      Register_Routine
        (T, Test_Searcher_Limit'Access,
         "idle: searchers are at most half the busy workers");
      Register_Routine
        (T, Test_Last_Searcher_Is_Told'Access,
         "idle: the last searcher to find work is told");
      Register_Routine
        (T, Test_Prepare_And_Cancel'Access,
         "idle: a cancelled sleep leaves a searcher");
      Register_Routine
        (T, Test_Wake_One_Claims_A_Sleeper'Access,
         "idle: Wake_One claims a sleeper as the searcher");
      Register_Routine
        (T, Test_Wake_One_Leaves_Sleepers_When_Somebody_Searches'Access,
         "idle: Wake_One wakes nobody while somebody searches");
      Register_Routine
        (T, Test_Sleep_Times_Out'Access, "idle: a sleep times out");
      Register_Routine
        (T, Test_Wake_Of_One_Worker'Access, "idle: waking one worker");
      Register_Routine
        (T, Test_Wake_All'Access, "idle: waking every worker");
      Register_Routine
        (T, Test_Sleeping_Worker_Is_Woken'Access,
         "idle: a sleeping worker is woken");
   end Register_Tests;

end Idle_Suite;
