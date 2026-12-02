with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Core.IO; use Gada.Core.IO;
with Gada.Core.Process;

procedure Main is
begin
   Gada.Core.IO.Print (Gada.Core.Ints.Int'(123));
   Gada.Core.IO.New_Line;
   Gada.Core.IO.Print ("hi");
   Gada.Core.IO.New_Line;
   Gada.Core.IO.Print ("iterations:");
   Gada.Core.IO.Print (" ");
   Gada.Core.IO.Print (Gada.Core.Ints.Int'(7));
   Gada.Core.IO.New_Line;
   Gada.Core.IO.Print (Gada.Core.Ints.Int'(7));
   Gada.Core.IO.Print (" ");
   Gada.Core.IO.Print ("items");
   Gada.Core.IO.New_Line;
   Gada.Core.IO.Print (Gada.Core.Ints.Int'(1));
   Gada.Core.IO.Print (" ");
   Gada.Core.IO.Print (Gada.Core.Ints.Int'(2));
   Gada.Core.IO.New_Line;
exception
   when E : others =>
      Gada.Core.Process.Unhandled (E);
end Main;
