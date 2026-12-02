with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Core.Maps;
with Gada.Core.Hash;

package body P is

   package Maps_Of_Int_To_Int is new Gada.Core.Maps
     (Key_Type      => Gada.Core.Ints.Int,
      Value_Type    => Gada.Core.Ints.Int,
      Hash          => Gada.Core.Hash.Hash_Int,
      Default_Value => 0);

   procedure F (M : Maps_Of_Int_To_Int.Map) is
   begin
      Maps_Of_Int_To_Int.Insert (M, 1, 2);
   end F;

end P;
