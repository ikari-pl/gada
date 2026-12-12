with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Core.Slices;

package body P is

   package Slices_Of_Int is new Gada.Core.Slices (Element_Type =>
         Gada.Core.Ints.Int);

   function First (S : Slices_Of_Int.Slice) return Gada.Core.Ints.Int;
   function At_K (S : Slices_Of_Int.Slice; I : Gada.Core.Ints.Int) return
         Gada.Core.Ints.Int;

   function First (S : Slices_Of_Int.Slice) return Gada.Core.Ints.Int is
   begin
      return Slices_Of_Int.Element (S, 0 + 1);
   end First;

   function At_K (S : Slices_Of_Int.Slice; I : Gada.Core.Ints.Int) return
         Gada.Core.Ints.Int is
   begin
      return Slices_Of_Int.Element (S, Integer (I) + 1);
   end At_K;

end P;
