with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Core.IO; use Gada.Core.IO;
with Gada.Core.Process;

procedure Main is

   function Demo (N : Gada.Core.Ints.Int) return Gada.Core.Ints.Int is
      X : Gada.Core.Ints.Int := 0;
   begin
      if 0 < N then
         for I in Gada.Core.Ints.Int range 0 .. N - 1 loop
            X := X + (I * 2);
         end loop;
      end if;
      if X > 100 then
         Gada.Core.IO.Print ("big");
         Gada.Core.IO.New_Line;
         return -X;
      elsif X < (-10) then
         Gada.Core.IO.Print ("small");
         Gada.Core.IO.New_Line;
         return X;
      end if;
      Gada.Core.IO.Print ("ok");
      Gada.Core.IO.New_Line;
      return X;
   end Demo;

begin
   null;
exception
   when E : others =>
      Gada.Core.Process.Unhandled (E);
end Main;
