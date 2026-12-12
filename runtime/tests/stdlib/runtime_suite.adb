--  Body of Runtime_Suite — see spec for test rationale.
--
--  Num_Goroutine's parked-blocker test spawns two goroutines that
--  park on a channel; the main task polls with a real delay (Yield is
--  a no-op outside a goroutine) and then releases them so Shutdown's
--  drain can finish.

pragma Warnings (Off, "use of an anonymous access type allocator");

with Ada.Environment_Variables;
with AUnit.Assertions; use AUnit.Assertions;

with Gada.Async.Channels.Unbounded;
with Gada.Async.Scheduler;
with Gada.Std.Runtime; use Gada.Std.Runtime;
with System.Atomic_Operations.Integer_Arithmetic;

package body Runtime_Suite is

   package Scheduler renames Gada.Async.Scheduler;

   package Unit_Channels is new Gada.Async.Channels.Unbounded (Boolean, False);

   --  Cross-task counter, bumped by blockers on both workers of an
   --  Init (Workers => 2): the bump must be atomic, since two blockers
   --  starting at once would otherwise lose one and the wait for 2
   --  would give up with both still parked (the lost update that hung
   --  scheduler_suite; see Scheduler_Suite.Counter).
   type Atomic_Count is new Integer with Atomic;
   package Count_Ops is
     new System.Atomic_Operations.Integer_Arithmetic (Atomic_Count);
   Ready_Count : aliased Atomic_Count := 0;

   Release_Chan : Unit_Channels.Channel;

   procedure Blocker_Body is
      V  : Boolean;
      OK : Boolean;
   begin
      Count_Ops.Atomic_Add (Ready_Count, 1);
      Unit_Channels.Receive (Release_Chan, V, OK);
   end Blocker_Body;

   overriding function Name
     (T : Runtime_Test) return AUnit.Message_String is
     (AUnit.Format ("Gada.Std.Runtime suite"));

   overriding procedure Register_Tests (T : in out Runtime_Test) is
      use AUnit.Test_Cases.Registration;
   begin
      Register_Routine (T, Test_Num_Goroutine'Access, "NumGoroutine");
      Register_Routine (T, Test_GOMAXPROCS'Access, "GOMAXPROCS");
      Register_Routine
        (T, Test_GOMAXPROCS_Environment'Access,
         "GOMAXPROCS from the environment");
      Register_Routine (T, Test_Gosched_And_GC'Access, "Gosched + GC");
   end Register_Tests;

   procedure Test_Num_Goroutine (T : in out
      AUnit.Test_Cases.Test_Case'Class) is
      N0 : Natural;
      Unused_G : Scheduler.Goroutine_Id;
   begin
      Scheduler.Shutdown;
      Scheduler.Init (Workers => 2);
      N0 := Num_Goroutine;   --  baseline AFTER the reset, not before
      Assert (N0 >= 1, "at least the main goroutine is counted");
      Release_Chan := Unit_Channels.Make;
      Ready_Count  := 0;
      Unused_G := Scheduler.Spawn (Blocker_Body'Access);
      Unused_G := Scheduler.Spawn (Blocker_Body'Access);
      --  Spawn bumps the live count synchronously; the poll just makes
      --  sure both blockers actually started.
      for I in 1 .. 5_000 loop
         exit when Ready_Count = 2;
         delay 0.001;
      end loop;
      --  Snapshot, then release both blockers BEFORE asserting: an
      --  Assert that fired first would leave them parked, and the next
      --  test's Shutdown would wait for them forever.
      declare
         Started : constant Atomic_Count := Ready_Count;
         Counted : constant Natural := Num_Goroutine;
      begin
         Unit_Channels.Send (Release_Chan, True);
         Unit_Channels.Send (Release_Chan, True);
         Scheduler.Shutdown;
         Assert (Started = 2, "both blockers started, got"
                 & Started'Image);
         Assert (Counted = N0 + 2, "NumGoroutine counts the 2 parked"
                 & " goroutines, got" & Natural'Image (Counted));
      end;
      Assert (Num_Goroutine = N0, "back to baseline after drain, got"
              & Natural'Image (Num_Goroutine));
   end Test_Num_Goroutine;

   procedure Test_GOMAXPROCS (T : in out
      AUnit.Test_Cases.Test_Case'Class) is
      Unused_G : Scheduler.Goroutine_Id;
   begin
      Scheduler.Shutdown;
      Scheduler.Init (Workers => 2);
      Assert (GOMAXPROCS (0) = 2, "query returns 2 workers");
      --  Resize from the main task (non-goroutine context): returns
      --  the old count and applies the new one.
      Assert (GOMAXPROCS (3) = 2, "set returns previous count");
      Assert (GOMAXPROCS (0) = 3, "resize applied, now 3");
      --  Regression (#10): with a goroutine parked on a channel only
      --  main will feed, a resize must not join it (that deadlocked).
      --  It is recorded instead and returns the old count at once.
      Release_Chan := Unit_Channels.Make;
      Ready_Count  := 0;
      Unused_G := Scheduler.Spawn (Blocker_Body'Access);
      for I in 1 .. 5_000 loop
         exit when Ready_Count = 1;
         delay 0.001;
      end loop;
      declare
         Old_Count : constant Natural := GOMAXPROCS (4);
         Live      : constant Natural := Scheduler.Live_Workers;
      begin
         --  Release the blocker before asserting (see Test_Num_Goroutine).
         Unit_Channels.Send (Release_Chan, True);
         Scheduler.Shutdown;
         Assert (Old_Count = 3, "live resize returns old count");
         Assert (Live = 3, "live pool not resized");
      end;
      --  Recorded request applies at the next default Init.
      Assert (GOMAXPROCS (0) = 4, "not running: reports the recorded 4");
      Scheduler.Init;
      Assert (Scheduler.Live_Workers = 4, "next Init used recorded 4");
      Scheduler.Shutdown;
      --  Before Init: recorded too (no stray pool is started).
      Assert (GOMAXPROCS (2) = 4, "pre-Init set returns old setting");
      Assert (not Scheduler.Is_Running, "pre-Init set starts nothing");
      Assert (Scheduler.Default_Workers = 2, "pre-Init set recorded");
      Scheduler.Set_Default_Workers (0);
   end Test_GOMAXPROCS;

   --  The GOMAXPROCS environment variable sets the default worker
   --  count, as it does in Go. A value that is not a positive number
   --  is ignored, a huge one is capped, and Set_Default_Workers wins.
   procedure Test_GOMAXPROCS_Environment (T : in out
      AUnit.Test_Cases.Test_Case'Class) is
      package Env renames Ada.Environment_Variables;
      Name      : constant String := "GOMAXPROCS";
      Was_Set   : constant Boolean := Env.Exists (Name);
      Old_Value : constant String := (if Was_Set then Env.Value (Name) else "");
      CPUs      : Positive;
   begin
      Scheduler.Shutdown;  --  whatever an earlier test left running
      Env.Clear (Name);
      CPUs := Scheduler.Default_Workers;
      Env.Set (Name, "3");
      Assert (Scheduler.Default_Workers = 3, "GOMAXPROCS=3 read");
      Scheduler.Init;
      Assert (Scheduler.Live_Workers = 3, "Init used GOMAXPROCS=3");
      Scheduler.Shutdown;
      Env.Set (Name, "999999999999999999999999");
      Assert (Scheduler.Default_Workers = 256, "huge value capped");
      Env.Set (Name, "0");
      Assert (Scheduler.Default_Workers = CPUs, "zero ignored");
      Env.Set (Name, "");
      Assert (Scheduler.Default_Workers = CPUs, "empty ignored");
      Env.Set (Name, "4x");
      Assert (Scheduler.Default_Workers = CPUs, "not a number ignored");
      Env.Set (Name, "-2");
      Assert (Scheduler.Default_Workers = CPUs, "negative ignored");
      Env.Set (Name, "5");
      Scheduler.Set_Default_Workers (2);
      Assert (Scheduler.Default_Workers = 2, "explicit setting wins");
      Scheduler.Set_Default_Workers (0);
      if Was_Set then
         Env.Set (Name, Old_Value);
      else
         Env.Clear (Name);
      end if;
   end Test_GOMAXPROCS_Environment;

   procedure Test_Gosched_And_GC (T : in out
      AUnit.Test_Cases.Test_Case'Class) is
   begin
      Gosched;  --  no-op outside a goroutine; must not raise
      GC;        --  full collection; must not raise
      Assert (Num_Goroutine >= 1, "runtime still sane after Gosched+GC");
   end Test_Gosched_And_GC;

end Runtime_Suite;
