with AUnit.Assertions;

with Gada.Async.Scheduler;
with Gada.Core.Memory;

package body Prestart_Suite is

   procedure Nothing is null;

   task type Spawner is
      entry Result (Raised, Registered : out Boolean);
   end Spawner;

   task body Spawner is
      G           : Gada.Async.Scheduler.Goroutine_Id;
      pragma Unreferenced (G);
      Did_Raise   : Boolean := False;
      Was_Started : Boolean;
   begin
      begin
         G := Gada.Async.Scheduler.Spawn (Nothing'Access);
      exception
         when Program_Error =>
            Did_Raise := True;
      end;
      Was_Started := Gada.Core.Memory.Is_Thread_Registered;
      accept Result (Raised, Registered : out Boolean) do
         Raised     := Did_Raise;
         Registered := Was_Started;
      end Result;
   end Spawner;

   --  Spawn before Init on a plain task must not initialise the collector
   --  there: that would attach the task's thread-local stack record as a
   --  root, which dangles once the task ends.
   procedure Test_Spawn_Before_Init_Leaves_Collector_Alone
     (T : in out AUnit.Test_Cases.Test_Case'Class);

   procedure Test_Spawn_Before_Init_Leaves_Collector_Alone
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Raised, Registered : Boolean;
   begin
      AUnit.Assertions.Assert
        (not Gada.Core.Memory.Is_Thread_Registered,
         "the collector is already initialised: run this suite first");
      declare
         S : Spawner;
      begin
         S.Result (Raised, Registered);
      end;
      AUnit.Assertions.Assert (Raised, "Spawn before Init did not raise");
      AUnit.Assertions.Assert
        (not Registered,
         "Spawn before Init initialised the collector on a plain task");
   end Test_Spawn_Before_Init_Leaves_Collector_Alone;

   overriding procedure Register_Tests (T : in out Prestart_Test) is
      use AUnit.Test_Cases.Registration;
   begin
      Register_Routine
        (T, Test_Spawn_Before_Init_Leaves_Collector_Alone'Access,
         "Spawn before Init on a plain task leaves the collector alone");
   end Register_Tests;

   overriding function Name (T : Prestart_Test) return AUnit.Message_String is
      pragma Unreferenced (T);
   begin
      return AUnit.Format ("Collector prestart suite (PKG=async.prestart)");
   end Name;

end Prestart_Suite;
