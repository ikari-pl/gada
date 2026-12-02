with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Async.Scheduler;

package body P is

   procedure F is
      procedure Gada_Go_Closure_1 is
      begin
         Worker;
      end Gada_Go_Closure_1;
      Gada_Unused_G : Gada.Async.Scheduler.Goroutine_Id;
   begin
      Gada_Unused_G := Gada.Async.Scheduler.Spawn
            (Gada_Go_Closure_1'Unrestricted_Access);
   end F;

end P;
