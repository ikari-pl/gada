with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Core.Slices;

package body P is

   package Slices_Of_Int is new Gada.Core.Slices (Element_Type =>
         Gada.Core.Ints.Int);

   function Mid (S : Slices_Of_Int.Slice) return Slices_Of_Int.Slice;
   function Tail (S : Slices_Of_Int.Slice) return Slices_Of_Int.Slice;
   function Head_n (S : Slices_Of_Int.Slice; N : Gada.Core.Ints.Int) return
         Slices_Of_Int.Slice;
   function Full (S : Slices_Of_Int.Slice) return Slices_Of_Int.Slice;

   function Mid (S : Slices_Of_Int.Slice) return Slices_Of_Int.Slice is
   begin
      return Slices_Of_Int.Slice_Of (S, 1 + 1, 3 + 1);
   end Mid;

   function Tail (S : Slices_Of_Int.Slice) return Slices_Of_Int.Slice is
   begin
      return Slices_Of_Int.Slice_Of (S, 1 + 1, Slices_Of_Int.Len (S) + 1);
   end Tail;

   function Head_n (S : Slices_Of_Int.Slice; N : Gada.Core.Ints.Int) return
         Slices_Of_Int.Slice is
   begin
      return Slices_Of_Int.Slice_Of (S, 1, Integer (N) + 1);
   end Head_n;

   function Full (S : Slices_Of_Int.Slice) return Slices_Of_Int.Slice is
   begin
      return Slices_Of_Int.Slice_Of (S, 1, Slices_Of_Int.Len (S) + 1);
   end Full;

end P;
