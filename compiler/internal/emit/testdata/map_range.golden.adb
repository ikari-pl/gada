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
      Total : Gada.Core.Ints.Int := 0;
   begin
      declare
         Gada_Cursor_1 : Maps_Of_Int_To_Int.Cursor := Maps_Of_Int_To_Int.First
               (M);
      begin
         while Maps_Of_Int_To_Int.Has_Element (M, Gada_Cursor_1) loop
            declare
               K : Gada.Core.Ints.Int := Maps_Of_Int_To_Int.Key (M,
                     Gada_Cursor_1);
               V : Gada.Core.Ints.Int := Maps_Of_Int_To_Int.Value (M,
                     Gada_Cursor_1);
            begin
               Total := (Total + K) + V;
            end;
            Gada_Cursor_1 := Maps_Of_Int_To_Int.Next (M, Gada_Cursor_1);
         end loop;
      end;
      return Total;
   end F;

end P;
