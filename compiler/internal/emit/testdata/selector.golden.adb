with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Core.IO; use Gada.Core.IO;
with Gada.Core.Process;

procedure Main is

   procedure Say;
   function Greet (Prefix : String) return String;

   procedure Say is
   begin
      Gada.Core.IO.Print ("hi");
      Gada.Core.IO.New_Line;
   end Say;

   function Greet (Prefix : String) return String is
   begin
      return Prefix;
   end Greet;

begin
   null;
exception
   when E : others =>
      Gada.Core.Process.Unhandled (E);
end Main;
