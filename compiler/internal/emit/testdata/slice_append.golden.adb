with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Core.Slices;

package body P is

   package Slices_Of_Int is new Gada.Core.Slices (Element_Type =>
         Gada.Core.Ints.Int);

   function Push (S : Slices_Of_Int.Slice; X : Gada.Core.Ints.Int) return
         Slices_Of_Int.Slice is
   begin
      return Slices_Of_Int.Append (S, X);
   end Push;

end P;
