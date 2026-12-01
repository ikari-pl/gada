with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Core.Panic;

package body P is

   package Panic_Of_Integer is new Gada.Core.Panic
     (Payload_Type => Gada.Core.Ints.Int,
      Default      => 0);

   function F return Gada.Core.Ints.Int is
   begin
      return Panic_Of_Integer.Recover;
   exception
      when Panic_Of_Integer.Panicking =>
         if Panic_Of_Integer.Is_Panicking then
            raise;
         end if;
         return 0;
   end F;

end P;
