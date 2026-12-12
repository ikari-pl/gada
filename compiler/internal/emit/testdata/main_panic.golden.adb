with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Core.Panic;
with Gada.Std.Any_Values;
with Gada.Core.Process;

procedure Main is

   package Panic_Of_Any is new Gada.Core.Panic
     (Payload_Type       => Gada.Std.Any_Values.Any_Value,
      Default            => Gada.Std.Any_Values.Nil_Value,
      Image              => Gada.Std.Any_Values.Image,
      From_Runtime_Error => Gada.Std.Any_Values.From_Runtime_Error);

   Gada_Panic_Base : constant Natural := Panic_Of_Any.Depth;
   Gada_Defer_Panicked : Boolean := False;

begin
   Panic_Of_Any.Do_Panic (Gada.Std.Any_Values.To_Any (Gada.Core.Ints.Int'(42)));
exception
   when E : others =>
      Panic_Of_Any.Capture (E);
      Panic_Of_Any.Main_Exit (E, Gada_Panic_Base, Gada_Defer_Panicked);
end Main;
