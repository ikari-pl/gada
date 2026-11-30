with Gada.Core.IO; use Gada.Core.IO;
with Gada.Core.Process;

procedure Main is
begin
   Print (123);
   New_Line;
   Print ("hi");
   New_Line;
   Print ("iterations:");
   Print (" ");
   Print (7);
   New_Line;
   Print (7);
   Print (" ");
   Print ("items");
   New_Line;
   Print (1);
   Print (" ");
   Print (2);
   New_Line;
exception
   when E : others =>
      Gada.Core.Process.Unhandled (E);
end Main;
