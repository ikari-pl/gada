--  Gada.Core.Bits body — see the spec for the Go semantics.

with Ada.Unchecked_Conversion;

package body Gada.Core.Bits with SPARK_Mode => On is

   type Word is mod 2 ** Integer'Size;

   function To_Word is new Ada.Unchecked_Conversion (Integer, Word);
   function To_Int is new Ada.Unchecked_Conversion (Word, Integer);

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
   begin
      if N < 0 then
         raise Constraint_Error with "negative shift amount";
      elsif N >= Integer'Size then
         return 0;
      end if;
      return To_Int (To_Word (L) * 2 ** N);
   end Shift_Left;

   function Shift_Right (L : Integer; N : Integer) return Integer is
   begin
      if N < 0 then
         raise Constraint_Error with "negative shift amount";
      elsif N >= Integer'Size then
         return (if L < 0 then -1 else 0);
      elsif L < 0 then
         --  Arithmetic shift: complement, logical shift, complement
         --  back, so the vacated high bits fill with ones.
         return To_Int (not ((not To_Word (L)) / 2 ** N));
      end if;
      return To_Int (To_Word (L) / 2 ** N);
   end Shift_Right;

end Gada.Core.Bits;
