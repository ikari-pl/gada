with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Core.Slices;

package body P is

   package Slices_Of_Int is new Gada.Core.Slices (Element_Type =>
         Gada.Core.Ints.Int);

   function Three return Slices_Of_Int.Slice is
   begin
      return Slices_Of_Int.From_Array ([1, 2, 3]);
   end Three;

end P;
