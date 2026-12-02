with Gada.Core.Ints; use Gada.Core.Ints;

package body P is

   procedure Count (N : Gada.Core.Ints.Int) is
   begin
      if 0 < N then
         for I in Gada.Core.Ints.Int range 0 .. N - 1 loop
            null;
         end loop;
      end if;
   end Count;

end P;
