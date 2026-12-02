with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Core.Maps;
with Gada.Core.Hash;

package body P is

   package Maps_Of_Int_To_Int is new Gada.Core.Maps
     (Key_Type      => Gada.Core.Ints.Int,
      Value_Type    => Gada.Core.Ints.Int,
      Hash          => Gada.Core.Hash.Hash_Int,
      Default_Value => 0);

   function F (M : Maps_Of_Int_To_Int.Map) return Gada.Core.Ints.Int is
   begin
      return Maps_Of_Int_To_Int.Get (M, 42);
   end F;

end P;
