with Gada.Core.Ints; use Gada.Core.Ints;

package body P is

   function Flip (X : Gada.Core.Ints.Int; Ok : Boolean) return
         Gada.Core.Ints.Int;
   function Always return Boolean;

   function Flip (X : Gada.Core.Ints.Int; Ok : Boolean) return
         Gada.Core.Ints.Int is
   begin
      null;
      if not Ok then
         return -X;
      end if;
      return X;
   end Flip;

   function Always return Boolean is
   begin
      return True;
   end Always;

end P;
