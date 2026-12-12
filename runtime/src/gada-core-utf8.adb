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

   function Encode_Rune (R : Gada.Core.Ints.Int64) return String is
      C : constant Natural :=
        (if R in 0 .. 16#D7FF# | 16#E000# .. 16#10_FFFF#
         then Natural (R) else Rune_Error);
   begin
      if C < 16#80# then
         return [Character'Val (C)];
      elsif C < 16#800# then
         return [Character'Val (16#C0# + C / 64),
                 Character'Val (16#80# + C mod 64)];
      elsif C < 16#1_0000# then
         return [Character'Val (16#E0# + C / 4096),
                 Character'Val (16#80# + C / 64 mod 64),
                 Character'Val (16#80# + C mod 64)];
      else
         return [Character'Val (16#F0# + C / 262_144),
                 Character'Val (16#80# + C / 4096 mod 64),
                 Character'Val (16#80# + C / 64 mod 64),
                 Character'Val (16#80# + C mod 64)];
      end if;
   end Encode_Rune;

   function Encode_Rune (R : Gada.Core.Ints.Uint64) return String is
      use type Gada.Core.Ints.Uint64;
   begin
      return Encode_Rune
        (Gada.Core.Ints.Int64 (Gada.Core.Ints.Uint64'Min (R, 16#11_0000#)));
   end Encode_Rune;

end Gada.Core.UTF8;
