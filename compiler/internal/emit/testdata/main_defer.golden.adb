with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Core.IO; use Gada.Core.IO;
with Gada.Core.Defer;
with Gada.Core.Process;

procedure Main is
begin
   declare
      Gada_Defer_Armed_1 : Boolean := False;
      procedure Gada_Defer_Closure_1 is
      begin
         if Gada_Defer_Armed_1 then
            Gada.Core.IO.Print ("end");
            Gada.Core.IO.New_Line;
         end if;
      end Gada_Defer_Closure_1;
      Gada_Defer_1 : Gada.Core.Defer.Defer_Block (Op =>
            Gada_Defer_Closure_1'Unrestricted_Access);
   begin
      Gada_Defer_Armed_1 := True;
      Gada.Core.IO.Print ("hello");
      Gada.Core.IO.New_Line;
   exception
      when E : Storage_Error =>
         Gada.Core.Process.Fatal (E);
         raise;
   end;
exception
   when E : others =>
      Gada.Core.Process.Unhandled (E);
end Main;
