with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Core.Process;
with Gada.Async.Scheduler;

procedure Main is

   procedure Worker;
   procedure Helper;

   procedure Worker is
   begin
      null;
   end Worker;

   procedure Helper is
      procedure Gada_Go_Closure_1 is
      begin
         Worker;
      end Gada_Go_Closure_1;
      Gada_Unused_G : Gada.Async.Scheduler.Goroutine_Id;
   begin
      Gada_Unused_G := Gada.Async.Scheduler.Spawn
            (Gada_Go_Closure_1'Unrestricted_Access);
   end Helper;

begin
   Gada.Async.Scheduler.Init;
   Gada.Async.Scheduler.Set_Deadlock_Detection (True);
   Helper;
   Gada.Core.Process.Exit_Main;
exception
   when E : others =>
      Gada.Core.Process.Unhandled (E);
end Main;
