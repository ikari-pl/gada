with Gada.Core.Ints; use Gada.Core.Ints;

package body P is

   function Add (A : Gada.Core.Ints.Int; B : Gada.Core.Ints.Int) return
         Gada.Core.Ints.Int;
   function Pi return Long_Float;

   function Add (A : Gada.Core.Ints.Int; B : Gada.Core.Ints.Int) return
         Gada.Core.Ints.Int is
   begin
      return A + B;
   end Add;

   function Pi return Long_Float is
   begin
      return 3.14;
   end Pi;

end P;
