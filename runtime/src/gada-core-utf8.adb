--  Gada.Core.UTF8 body — see the spec for the Go semantics.

package body Gada.Core.UTF8 with SPARK_Mode => On is

   procedure Decode_Rune
     (S     : String;
      Pos   : Positive;
      R     : out Integer;
      Width : out Positive)
   is
      B0 : constant Natural := Character'Pos (S (Pos));
      Avail : constant Positive := S'Last - Pos + 1;
      Need  : Positive;
      Lo, Hi : Natural := 16#80#;  --  accepted range of the second byte
      Acc   : Natural;
   begin
      R := Rune_Error;
      Width := 1;
      if B0 < 16#80# then
         R := B0;
         return;
      elsif B0 in 16#C2# .. 16#DF# then
         Need := 2;
         Acc := B0 - 16#C0#;
         Hi := 16#BF#;
      elsif B0 in 16#E0# .. 16#EF# then
         Need := 3;
         Acc := B0 - 16#E0#;
         Lo := (if B0 = 16#E0# then 16#A0# else 16#80#);
         Hi := (if B0 = 16#ED# then 16#9F# else 16#BF#);
      elsif B0 in 16#F0# .. 16#F4# then
         Need := 4;
         Acc := B0 - 16#F0#;
         Lo := (if B0 = 16#F0# then 16#90# else 16#80#);
         Hi := (if B0 = 16#F4# then 16#8F# else 16#BF#);
      else
         return;  --  continuation byte, C0/C1 overlong lead, F5..FF
      end if;
      if Avail < Need then
         return;
      end if;
      for I in 1 .. Need - 1 loop
         declare
            B : constant Natural := Character'Pos (S (Pos + I));
         begin
            if (if I = 1 then B not in Lo .. Hi
                else B not in 16#80# .. 16#BF#)
            then
               return;
            end if;
            Acc := Acc * 64 + (B - 16#80#);
         end;
      end loop;
      R := Acc;
      Width := Need;
   end Decode_Rune;

end Gada.Core.UTF8;
