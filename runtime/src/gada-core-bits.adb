--  Gada.Core.Bits body — see the spec for the Go semantics.

with Ada.Unchecked_Conversion;

package body Gada.Core.Bits with SPARK_Mode => On is

   type Word is mod 2 ** Integer'Size;

   function To_Word is new Ada.Unchecked_Conversion (Integer, Word);
   function To_Int is new Ada.Unchecked_Conversion (Word, Integer);

   --  Go's 64-bit `int` word, for Shift_Left.
   type Word64 is mod 2 ** 64;
   type Int64 is range -2 ** 63 .. 2 ** 63 - 1;
   function To_Int64 is new Ada.Unchecked_Conversion (Word64, Int64);

   function Bit_And (L, R : Integer) return Integer is
     (To_Int (To_Word (L) and To_Word (R)));

   function Bit_Or (L, R : Integer) return Integer is
     (To_Int (To_Word (L) or To_Word (R)));

   function Bit_Xor (L, R : Integer) return Integer is
     (To_Int (To_Word (L) xor To_Word (R)));

   function Bit_And_Not (L, R : Integer) return Integer is
     (To_Int (To_Word (L) and not To_Word (R)));

   function Bit_Not (X : Integer) return Integer is
     (To_Int (not To_Word (X)));

   function Shift_Left (L : Integer; N : Integer) return Integer is
      R : Int64;
   begin
      if N < 0 then
         raise Constraint_Error with "negative shift amount";
      elsif N >= 64 then
         return 0;
      end if;
      --  Word64'Mod is L's two's-complement (sign-extended) word.
      R := To_Int64 (Word64'Mod (L) * 2 ** N);
      if R not in Int64 (Integer'First) .. Int64 (Integer'Last) then
         raise Constraint_Error with
           "shift result overflows GADA int (32-bit until ADR-0012)";
      end if;
      return Integer (R);
   end Shift_Left;

   function Shift_Right (L : Integer; N : Integer) return Integer is
   begin
      if N < 0 then
         raise Constraint_Error with "negative shift amount";
      elsif N >= Integer'Size then
         --  Also Go's 64-bit result: every Integer fits in 32 bits.
         return (if L < 0 then -1 else 0);
      elsif L < 0 then
         --  Arithmetic shift: complement, logical shift, complement
         --  back, so the vacated high bits fill with ones.
         return To_Int (not ((not To_Word (L)) / 2 ** N));
      end if;
      return To_Int (To_Word (L) / 2 ** N);
   end Shift_Right;

end Gada.Core.Bits;
