with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Core.Panic;
with Gada.Std.Any_Values;

package body P is

   package Panic_Of_Any is new Gada.Core.Panic
     (Payload_Type       => Gada.Std.Any_Values.Any_Value,
      Default            => Gada.Std.Any_Values.Nil_Value,
      Image              => Gada.Std.Any_Values.Image,
      From_Runtime_Error => Gada.Std.Any_Values.From_Runtime_Error);

   function F return Boolean is
      Gada_Recover_Token : constant Natural := Panic_Of_Any.Take_Recover_Token;
   begin
      return not Gada.Std.Any_Values.Is_Nil (Panic_Of_Any.Recover
            (Gada_Recover_Token));
   end F;

end P;
