with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Core.IO; use Gada.Core.IO;
with Gada.Core.Process;

procedure Main is
begin
   Gada.Core.IO.Print ("hello, GADA");
   Gada.Core.IO.New_Line;
exception
   when E : others =>
      Gada.Core.Process.Unhandled (E);
end Main;
