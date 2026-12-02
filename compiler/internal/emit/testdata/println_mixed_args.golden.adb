with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Core.IO; use Gada.Core.IO;
with Gada.Core.Process;

procedure Main is
begin
   Print (Gada.Core.Ints.Int'(123));
   New_Line;
   Print ("hi");
   New_Line;
   Print ("iterations:");
   Print (" ");
   Print (Gada.Core.Ints.Int'(7));
   New_Line;
   Print (Gada.Core.Ints.Int'(7));
   Print (" ");
   Print ("items");
   New_Line;
   Print (Gada.Core.Ints.Int'(1));
   Print (" ");
   Print (Gada.Core.Ints.Int'(2));
   New_Line;
exception
   when E : others =>
      Gada.Core.Process.Unhandled (E);
end Main;
