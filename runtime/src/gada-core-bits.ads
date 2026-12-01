--  Gada.Core.Bits — Go's integer bitwise operators over Ada Integer.
--
--  Ada's signed integer types have no bitwise operators; Go's `int`
--  (emitted as Ada `Integer`) has six: `&`, `|`, `^`, `&^`, `<<`, `>>`
--  plus unary `^`. The compiler lowers each to a call here (the
--  compound-assignment forms `&=` … `>>=` and `&^=` included,
--  roadmap/09-language-completeness.md "Statements" item).
--
--  Go's `int` is 64 bits on every supported host, while GADA's `int`
--  is Ada `Integer` (32 bits in GNAT) until the numeric-types ADR
--  (0012) settles widths. Every operation therefore computes Go's
--  64-bit result for the sign-extended operands, and a result that does
--  not fit in Integer raises Constraint_Error — as Integer `*` and `+`
--  overflow already do — instead of silently wrapping at 32 bits:
--    - And/Or/Xor/And_Not/Bit_Not act bitwise on the two's-complement
--      representation (their 64-bit result always fits: bitwise ops
--      commute with sign extension);
--    - Shift_Left drops the bits shifted out of the 64-bit word, as Go
--      does; a count of 64 or more yields 0. A result outside Integer
--      (`1 << 31`, `1 << 40`) raises; one that fits (`0 << 40`,
--      `2**30 << 34 = 0` after Go's 64-bit wrap) is returned;
--    - Shift_Right is arithmetic (sign-filling); a count of 32 or more
--      yields 0 for a non-negative operand and -1 for a negative one,
--      which is also Go's 64-bit result for any Integer operand;
--    - a negative shift count is a Go run-time panic; here it raises
--      Constraint_Error (an unrecovered panic either way).
--  docs/imperfections.md records the 32-bit `int` limitation.
--
--  SPARK posture: `SPARK_Mode => On`. Pure modular arithmetic on word
--  types with no invalid bit patterns, no globals.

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
