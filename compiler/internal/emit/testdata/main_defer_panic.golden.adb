with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Core.IO; use Gada.Core.IO;
with Gada.Core.Defer;
with Gada.Core.Panic;
with Gada.Core.Process;

procedure Main is

   package Panic_Of_Integer is new Gada.Core.Panic
     (Payload_Type => Gada.Core.Ints.Int,
      Default      => 0);

   procedure Rescue is
   begin
      if Panic_Of_Integer.Recover /= 0 then
         Print ("rescued");
         New_Line;
      end if;
   exception
      when Panic_Of_Integer.Panicking =>
         if Panic_Of_Integer.Is_Panicking then
            raise;
         end if;
   end Rescue;

begin
   declare
      Gada_Defer_Armed_1 : Boolean := False;
      procedure Gada_Defer_Closure_1 is
      begin
         if Gada_Defer_Armed_1 then
            Rescue;
         end if;
      end Gada_Defer_Closure_1;
      Gada_Defer_1 : Gada.Core.Defer.Defer_Block (Op =>
            Gada_Defer_Closure_1'Unrestricted_Access);
   begin
      Gada_Defer_Armed_1 := True;
      Panic_Of_Integer.Do_Panic (42);
   end;
exception
   when E : Panic_Of_Integer.Panicking =>
      if Panic_Of_Integer.Is_Panicking then
         Gada.Core.Process.Unhandled_Panic (E);
      end if;
   when E : others =>
      Gada.Core.Process.Unhandled (E);
end Main;
