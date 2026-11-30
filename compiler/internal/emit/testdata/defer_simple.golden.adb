with Gada.Core.Defer;

package body P is

   procedure F is
      procedure Gada_Defer_Closure_1 is
      begin
         Cleanup;
      end Gada_Defer_Closure_1;
      Gada_Defer_1 : Gada.Core.Defer.Defer_Block (Op =>
            Gada_Defer_Closure_1'Unrestricted_Access);
   begin
      null;
   end F;

end P;
