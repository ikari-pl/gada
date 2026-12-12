with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Core.Maps;
with Gada.Core.Hash;

package body P is

   package Maps_Of_Int_To_Int is new Gada.Core.Maps
     (Key_Type      => Gada.Core.Ints.Int,
      Value_Type    => Gada.Core.Ints.Int,
      Hash          => Gada.Core.Hash.Hash_Int,
      Default_Value => 0);

   function F return Gada.Core.Ints.Int is
      M : Maps_Of_Int_To_Int.Map := Maps_Of_Int_To_Int.From_Pairs ([(K => 1, V
            => 2), (K => 3, V => 4)]);
      E : Maps_Of_Int_To_Int.Map := Maps_Of_Int_To_Int.Make_Map;
   begin
      return Gada.Core.Ints.Int (Maps_Of_Int_To_Int.Length (M)) +
            Gada.Core.Ints.Int (Maps_Of_Int_To_Int.Length (E));
   end F;

end P;
