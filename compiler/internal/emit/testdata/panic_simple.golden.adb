with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Core.Panic;

package body P is

   package Panic_Of_Integer is new Gada.Core.Panic
     (Payload_Type => Gada.Core.Ints.Int,
      Default      => 0);

   procedure F is
   begin
      Panic_Of_Integer.Do_Panic (42);
   exception
      when Panic_Of_Integer.Panicking =>
         if Panic_Of_Integer.Is_Panicking then
            raise;
         end if;
   end F;

end P;
