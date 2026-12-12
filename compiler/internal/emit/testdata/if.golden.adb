with Gada.Core.Ints; use Gada.Core.Ints;

package body P is

   function Choose (X : Gada.Core.Ints.Int) return Gada.Core.Ints.Int is
   begin
      if X < 0 then
         return -1;
      elsif X = 0 then
         return 0;
      else
         return 1;
      end if;
   end Choose;

end P;
