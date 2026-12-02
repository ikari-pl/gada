with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Core.IO; use Gada.Core.IO;
with Gada.Core.Process;
with Gada.Reflect.Types;
with Gada.Reflect.Registry;
with Gada.Reflect.Interfaces;
with Main_Types;
use Main_Types;

procedure Main is

   G : Gauge := Gauge'(Reading => 7);

begin
   Gada.Core.IO.Print (G.Reading);
   Gada.Core.IO.New_Line;
exception
   when E : others =>
      Gada.Core.Process.Unhandled (E);
end Main;
