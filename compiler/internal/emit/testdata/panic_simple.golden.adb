with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Core.Panic;
with Gada.Std.Any_Values;

package body P is

   package Panic_Of_Any is new Gada.Core.Panic
     (Payload_Type       => Gada.Std.Any_Values.Any_Value,
      Default            => Gada.Std.Any_Values.Nil_Value,
      Image              => Gada.Std.Any_Values.Image,
      From_Runtime_Error => Gada.Std.Any_Values.From_Runtime_Error);

   procedure F is
   begin
      Panic_Of_Any.Do_Panic (Gada.Std.Any_Values.To_Any
            (Gada.Core.Ints.Int'(42)));
   end F;

end P;
