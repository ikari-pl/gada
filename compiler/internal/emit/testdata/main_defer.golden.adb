with Gada.Core.IO; use Gada.Core.IO;
with Gada.Core.Defer;

procedure Main is

   procedure Gada_Defer_Closure_1 is
   begin
      Print ("end");
      New_Line;
   end Gada_Defer_Closure_1;
   Gada_Defer_1 : Gada.Core.Defer.Defer_Block (Op =>
         Gada_Defer_Closure_1'Unrestricted_Access);

begin
   Print ("hello");
   New_Line;
end Main;
