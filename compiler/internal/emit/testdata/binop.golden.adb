with Gada.Core.Ints; use Gada.Core.Ints;

package body P is

   function Compute (A : Gada.Core.Ints.Int; B : Gada.Core.Ints.Int) return
         Gada.Core.Ints.Int is
   begin
      return (A + B) - ((A * B) / 2);
   end Compute;

end P;
