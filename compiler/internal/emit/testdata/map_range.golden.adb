with Gada.Core.Maps;
with Gada.Core.Hash;

package body P is

   package Maps_Of_Integer_To_Integer is new Gada.Core.Maps
     (Key_Type      => Integer,
      Value_Type    => Integer,
      Hash          => Gada.Core.Hash.Hash_Integer,
      Default_Value => 0);

   function F (M : Maps_Of_Integer_To_Integer.Map) return Integer is
      Total : Integer := 0;
   begin
      declare
         Gada_Cursor_1 : Maps_Of_Integer_To_Integer.Cursor :=
               Maps_Of_Integer_To_Integer.First (M);
      begin
         while Maps_Of_Integer_To_Integer.Has_Element (M, Gada_Cursor_1) loop
            declare
               K : Integer := Maps_Of_Integer_To_Integer.Key (M, Gada_Cursor_1);
               V : Integer := Maps_Of_Integer_To_Integer.Value (M,
                     Gada_Cursor_1);
            begin
               Total := (Total + K) + V;
            end;
            Gada_Cursor_1 := Maps_Of_Integer_To_Integer.Next (M, Gada_Cursor_1);
         end loop;
      end;
      return Total;
   end F;

end P;
