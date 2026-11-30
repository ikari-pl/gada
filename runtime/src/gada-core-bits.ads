--  Gada.Core.Bits — Go's integer bitwise operators over Ada Integer.
--
--  Ada's signed integer types have no bitwise operators; Go's `int`
--  (emitted as Ada `Integer`) has six: `&`, `|`, `^`, `&^`, `<<`, `>>`
--  plus unary `^`. The compiler lowers each to a call here (the
--  compound-assignment forms `&=` … `>>=` and `&^=` included,
--  roadmap/09-language-completeness.md "Statements" item).
--
--  Semantics follow the Go spec on a two's-complement word of
--  Integer'Size bits:
--    - And/Or/Xor/And_Not/Bit_Not act bitwise on the two's-complement
--      representation;
--    - Shift_Left drops bits shifted out (wraps, never raises); a count
--      of Integer'Size or more yields 0;
--    - Shift_Right is arithmetic (sign-filling); a count of
--      Integer'Size or more yields 0 for a non-negative operand and -1
--      for a negative one;
--    - a negative shift count is a Go run-time panic; here it raises
--      Constraint_Error (an unrecovered panic either way).
--
--  SPARK posture: `SPARK_Mode => On`. Pure modular arithmetic on a
--  word type with no invalid bit patterns, no globals.

package Gada.Core.Bits with SPARK_Mode => On is

   function Bit_And (L, R : Integer) return Integer;
   function Bit_Or (L, R : Integer) return Integer;
   function Bit_Xor (L, R : Integer) return Integer;
   function Bit_And_Not (L, R : Integer) return Integer;
   function Bit_Not (X : Integer) return Integer;

   --  The Pre documents the Go contract for SPARK callers; it is not
   --  checked at run time without -gnata, so the bodies also raise.
   function Shift_Left (L : Integer; N : Integer) return Integer
     with Pre => N >= 0;
   function Shift_Right (L : Integer; N : Integer) return Integer
     with Pre => N >= 0;

end Gada.Core.Bits;
