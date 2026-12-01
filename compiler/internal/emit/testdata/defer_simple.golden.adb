with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Core.Defer;

package body P is

   procedure F is
      Gada_Defer_Armed_1 : Boolean := False;
      procedure Gada_Defer_Closure_1 is
      begin
         if Gada_Defer_Armed_1 then
            Cleanup;
         end if;
      end Gada_Defer_Closure_1;
      Gada_Defer_1 : Gada.Core.Defer.Defer_Block (Op =>
            Gada_Defer_Closure_1'Unrestricted_Access);
   begin
      Gada_Defer_Armed_1 := True;
   end F;

end P;
