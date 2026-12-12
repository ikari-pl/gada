with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Core.Slices;

package body P is

   package Slices_Of_Int is new Gada.Core.Slices (Element_Type =>
         Gada.Core.Ints.Int);

   function Size (S : Slices_Of_Int.Slice) return Gada.Core.Ints.Int;
   function Room (S : Slices_Of_Int.Slice) return Gada.Core.Ints.Int;

   function Size (S : Slices_Of_Int.Slice) return Gada.Core.Ints.Int is
   begin
      return Gada.Core.Ints.Int (Slices_Of_Int.Len (S));
   end Size;

   function Room (S : Slices_Of_Int.Slice) return Gada.Core.Ints.Int is
   begin
      return Gada.Core.Ints.Int (Slices_Of_Int.Cap (S));
   end Room;

end P;
