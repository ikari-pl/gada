--  Gada.Core.Ints — Go's integer types and their wrap-around arithmetic.
--
--  docs/adr/0012-integer-overflow-semantics.md (accepted 2026-11-30)
--  is the contract. In short:
--
--    - every Go integer type is a distinct Ada type declared here;
--    - the unsigned ones are modular types and keep their predefined
--      operators, which already wrap as Go's do;
--    - the signed ones are ordinary signed range types whose arithmetic
--      operators are overridden to wrap: each computes in the
--      same-width modular type and maps the bits back with an
--      arithmetic identity (no Unchecked_Conversion, no Suppress).
--      Comparisons, 'Image, literals and indexing stay predefined.
--    - `/` by zero and `rem` by zero raise Constraint_Error, Go's
--      "integer divide by zero" panic. Their `Pre => R /= 0` is the
--      SPARK contract (the caller proves the divisor non-zero); no
--      GADA build enables assertions, so at run time the check stays
--      the predefined division's;
--    - Go `int`/`uint` are word-sized (decision 6).
--
--  Emitted code uses plain operator syntax (`A + B`, `A rem B`,
--  `A and not B`); overload resolution selects these bodies. Shifts
--  are `Shl`/`Shr` with a Natural count, and a conversion `T(x)` to a
--  signed kind is `To_T (UT'Mod (X))`, to an unsigned kind `UT'Mod (X)`
--  — both truncate as Go does and never raise.
--
--  Ordering rule (ADR-0012 "Consequences"): every helper an overriding
--  operator uses is declared before that operator, so the helper's own
--  operators resolve to the predefined ones and never recurse.
--
--  -mode=spark (decision 7) keeps these types and makes signed
--  overflow a proof obligation; the compiler has no -mode=spark yet,
--  and the emitter names this unit in exactly one place
--  (emit.intsUnit) so that switch stays one change.
--
--  SPARK posture: SPARK_Mode => On, no body, no elaboration code, no
--  heap: usable unchanged under Ravenscar/Jorvik and light runtimes.
--  ADR-0012 asks for `Pure`; that categorization is unavailable while
--  the parent Gada.Core is not Pure (it has Elaborate_Body), the same
--  limit Gada.Core.Hash documents. The unit is pure in substance.

with Interfaces;
with System;

package Gada.Core.Ints with SPARK_Mode => On is

   use type Interfaces.Integer_8;
   use type Interfaces.Integer_16;
   use type Interfaces.Integer_32;
   use type Interfaces.Integer_64;

   --  Unsigned kinds: modular, predefined operators.

   type Uint8 is new Interfaces.Unsigned_8;     --  byte
   type Uint16 is new Interfaces.Unsigned_16;
   type Uint32 is new Interfaces.Unsigned_32;
   type Uint64 is new Interfaces.Unsigned_64;
   type Uint is mod 2 ** System.Word_Size;
   type Uintptr is mod System.Memory_Size;

   --  The word-sized signed base of Int: Int derives from it so the
   --  overriding operators below can reach the predefined ones through
   --  a conversion, exactly as the fixed-width kinds reach theirs
   --  through Interfaces.Integer_N. Internal: its operators are the
   --  predefined checking ones, so neither emitted code nor an Ada
   --  caller should compute in Word_Int (Go int is Int).
   type Word_Int is
     range -2 ** (System.Word_Size - 1) .. 2 ** (System.Word_Size - 1) - 1
     with Size => System.Word_Size;

   --  Signed kinds.

   type Int8 is new Interfaces.Integer_8;
   type Int16 is new Interfaces.Integer_16;
   type Int32 is new Interfaces.Integer_32;     --  rune
   type Int64 is new Interfaces.Integer_64;
   type Int is new Word_Int;

   --  Bits -> signed value: the two's-complement reading of U. This is
   --  also Go's truncating conversion to the signed kind, applied to
   --  `UT'Mod (X)`.

   function To_Int8 (U : Uint8) return Int8 is
     (if U <= Uint8 (Int8'Last) then Int8 (U) else -Int8 (not U) - 1)
     with Inline_Always;
   function To_Int16 (U : Uint16) return Int16 is
     (if U <= Uint16 (Int16'Last) then Int16 (U) else -Int16 (not U) - 1)
     with Inline_Always;
   function To_Int32 (U : Uint32) return Int32 is
     (if U <= Uint32 (Int32'Last) then Int32 (U) else -Int32 (not U) - 1)
     with Inline_Always;
   function To_Int64 (U : Uint64) return Int64 is
     (if U <= Uint64 (Int64'Last) then Int64 (U) else -Int64 (not U) - 1)
     with Inline_Always;
   function To_Int (U : Uint) return Int is
     (if U <= Uint (Int'Last) then Int (U) else -Int (not U) - 1)
     with Inline_Always;

   --  Shifts. Go defines `x << n` and `x >> n` for every n >= 0: a
   --  count at or past the width gives 0 (or the sign fill for a
   --  signed `>>`). A negative count is a Go run-time panic; the
   --  Natural parameter's range check raises Constraint_Error for it.

   function Shl (X : Uint64; N : Natural) return Uint64 is
     (if N >= Uint64'Size then 0 else Shift_Left (X, N))
     with Inline_Always;
   function Shr (X : Uint64; N : Natural) return Uint64 is
     (if N >= Uint64'Size then 0 else Shift_Right (X, N))
     with Inline_Always;
   function Shl (X : Uint32; N : Natural) return Uint32 is
     (if N >= Uint32'Size then 0 else Shift_Left (X, N))
     with Inline_Always;
   function Shr (X : Uint32; N : Natural) return Uint32 is
     (if N >= Uint32'Size then 0 else Shift_Right (X, N))
     with Inline_Always;
   function Shl (X : Uint16; N : Natural) return Uint16 is
     (if N >= Uint16'Size then 0 else Shift_Left (X, N))
     with Inline_Always;
   function Shr (X : Uint16; N : Natural) return Uint16 is
     (if N >= Uint16'Size then 0 else Shift_Right (X, N))
     with Inline_Always;
   function Shl (X : Uint8; N : Natural) return Uint8 is
     (if N >= Uint8'Size then 0 else Shift_Left (X, N))
     with Inline_Always;
   function Shr (X : Uint8; N : Natural) return Uint8 is
     (if N >= Uint8'Size then 0 else Shift_Right (X, N))
     with Inline_Always;
   --  Uint and Uintptr have no intrinsic shifts (they are not derived
   --  from Interfaces); they shift as Uint64 and truncate, which is
   --  exact because neither is wider than 64 bits.
   function Shl (X : Uint; N : Natural) return Uint is
     (if N >= Uint'Size then 0 else Uint'Mod (Shl (Uint64 (X), N)))
     with Inline_Always;
   function Shr (X : Uint; N : Natural) return Uint is
     (if N >= Uint'Size then 0 else Uint'Mod (Shr (Uint64 (X), N)))
     with Inline_Always;
   function Shl (X : Uintptr; N : Natural) return Uintptr is
     (if N >= Uintptr'Size then 0 else Uintptr'Mod (Shl (Uint64 (X), N)))
     with Inline_Always;
   function Shr (X : Uintptr; N : Natural) return Uintptr is
     (if N >= Uintptr'Size then 0 else Uintptr'Mod (Shr (Uint64 (X), N)))
     with Inline_Always;

   --  Signed shifts: `<<` shifts the bits; `>>` is arithmetic. Shifting
   --  the sign-extended 64-bit pattern and truncating is exact for
   --  every width up to 64.
   function Shl (X : Int64; N : Natural) return Int64 is
     (To_Int64 (Shl (Uint64'Mod (X), N)))
     with Inline_Always;
   function Shr (X : Int64; N : Natural) return Int64 is
     (if N >= Int64'Size then (if X < 0 then -1 else 0)
      else To_Int64 (Shift_Right_Arithmetic (Uint64'Mod (X), N)))
     with Inline_Always;
   function Shl (X : Int32; N : Natural) return Int32 is
     (To_Int32 (Shl (Uint32'Mod (X), N)))
     with Inline_Always;
   function Shr (X : Int32; N : Natural) return Int32 is
     (if N >= Int32'Size then (if X < 0 then -1 else 0)
      else To_Int32 (Shift_Right_Arithmetic (Uint32'Mod (X), N)))
     with Inline_Always;
   function Shl (X : Int16; N : Natural) return Int16 is
     (To_Int16 (Shl (Uint16'Mod (X), N)))
     with Inline_Always;
   function Shr (X : Int16; N : Natural) return Int16 is
     (if N >= Int16'Size then (if X < 0 then -1 else 0)
      else To_Int16 (Shift_Right_Arithmetic (Uint16'Mod (X), N)))
     with Inline_Always;
   function Shl (X : Int8; N : Natural) return Int8 is
     (To_Int8 (Shl (Uint8'Mod (X), N)))
     with Inline_Always;
   function Shr (X : Int8; N : Natural) return Int8 is
     (if N >= Int8'Size then (if X < 0 then -1 else 0)
      else To_Int8 (Shift_Right_Arithmetic (Uint8'Mod (X), N)))
     with Inline_Always;
   function Shl (X : Int; N : Natural) return Int is
     (To_Int (Shl (Uint'Mod (X), N)))
     with Inline_Always;
   function Shr (X : Int; N : Natural) return Int is
     (if N >= Int'Size then (if X < 0 then -1 else 0)
      else To_Int (Uint'Mod (Shift_Right_Arithmetic (Uint64'Mod (X), N))))
     with Inline_Always;

   --  The Natural count of a shift by a signed N, capped at 64 (every
   --  count at or past the width shifts the same). A negative count is
   --  Go's "negative shift amount" run-time panic: raised here with
   --  Go's text, which Ada's range check on Natural would not carry.
   --  Not SPARK: the raise is the point.
   function Shift_Count (N : Int64) return Natural is
     (if N < 0 then raise Constraint_Error with "negative shift amount"
      else Natural (Int64'Min (N, 64)))
     with SPARK_Mode => Off, Inline_Always;
   function Shift_Count (N : Int32) return Natural is
     (Shift_Count (Int64 (N)))
     with SPARK_Mode => Off, Inline_Always;
   function Shift_Count (N : Int16) return Natural is
     (Shift_Count (Int64 (N)))
     with SPARK_Mode => Off, Inline_Always;
   function Shift_Count (N : Int8) return Natural is
     (Shift_Count (Int64 (N)))
     with SPARK_Mode => Off, Inline_Always;
   --  Int spells the check out rather than converting to Int64: Int is
   --  word-sized, so on 64-bit targets that conversion compiles to
   --  nothing and the inlined copy carries no code for this line —
   --  gcov then counts only the never-called out-of-line copy.
   function Shift_Count (N : Int) return Natural is
     (if N < 0 then raise Constraint_Error with "negative shift amount"
      else Natural (Int'Min (N, 64)))
     with SPARK_Mode => Off, Inline_Always;

   --  Wrapping signed operators. Unary "-" comes first: "/" uses it
   --  for MinInt / -1, which Go defines as MinInt.

   overriding function "-" (X : Int64) return Int64 is
     (To_Int64 (-Uint64'Mod (X))) with Inline_Always;
   overriding function "+" (L, R : Int64) return Int64 is
     (To_Int64 (Uint64'Mod (L) + Uint64'Mod (R))) with Inline_Always;
   overriding function "-" (L, R : Int64) return Int64 is
     (To_Int64 (Uint64'Mod (L) - Uint64'Mod (R))) with Inline_Always;
   overriding function "*" (L, R : Int64) return Int64 is
     (To_Int64 (Uint64'Mod (L) * Uint64'Mod (R))) with Inline_Always;
   overriding function "/" (L, R : Int64) return Int64 is
     (if R = -1 then -L
      else Int64 (Interfaces.Integer_64 (L) / Interfaces.Integer_64 (R)))
     with Pre => R /= 0, Inline_Always;
   overriding function "rem" (L, R : Int64) return Int64 is
     (if R = -1 then 0
      else Int64 (Interfaces.Integer_64 (L) rem Interfaces.Integer_64 (R)))
     with Pre => R /= 0, Inline_Always;
   function "and" (L, R : Int64) return Int64 is
     (To_Int64 (Uint64'Mod (L) and Uint64'Mod (R))) with Inline_Always;
   function "or" (L, R : Int64) return Int64 is
     (To_Int64 (Uint64'Mod (L) or Uint64'Mod (R))) with Inline_Always;
   function "xor" (L, R : Int64) return Int64 is
     (To_Int64 (Uint64'Mod (L) xor Uint64'Mod (R))) with Inline_Always;
   function "not" (X : Int64) return Int64 is
     (To_Int64 (not Uint64'Mod (X))) with Inline_Always;

   overriding function "-" (X : Int32) return Int32 is
     (To_Int32 (-Uint32'Mod (X))) with Inline_Always;
   overriding function "+" (L, R : Int32) return Int32 is
     (To_Int32 (Uint32'Mod (L) + Uint32'Mod (R))) with Inline_Always;
   overriding function "-" (L, R : Int32) return Int32 is
     (To_Int32 (Uint32'Mod (L) - Uint32'Mod (R))) with Inline_Always;
   overriding function "*" (L, R : Int32) return Int32 is
     (To_Int32 (Uint32'Mod (L) * Uint32'Mod (R))) with Inline_Always;
   overriding function "/" (L, R : Int32) return Int32 is
     (if R = -1 then -L
      else Int32 (Interfaces.Integer_32 (L) / Interfaces.Integer_32 (R)))
     with Pre => R /= 0, Inline_Always;
   overriding function "rem" (L, R : Int32) return Int32 is
     (if R = -1 then 0
      else Int32 (Interfaces.Integer_32 (L) rem Interfaces.Integer_32 (R)))
     with Pre => R /= 0, Inline_Always;
   function "and" (L, R : Int32) return Int32 is
     (To_Int32 (Uint32'Mod (L) and Uint32'Mod (R))) with Inline_Always;
   function "or" (L, R : Int32) return Int32 is
     (To_Int32 (Uint32'Mod (L) or Uint32'Mod (R))) with Inline_Always;
   function "xor" (L, R : Int32) return Int32 is
     (To_Int32 (Uint32'Mod (L) xor Uint32'Mod (R))) with Inline_Always;
   function "not" (X : Int32) return Int32 is
     (To_Int32 (not Uint32'Mod (X))) with Inline_Always;

   overriding function "-" (X : Int16) return Int16 is
     (To_Int16 (-Uint16'Mod (X))) with Inline_Always;
   overriding function "+" (L, R : Int16) return Int16 is
     (To_Int16 (Uint16'Mod (L) + Uint16'Mod (R))) with Inline_Always;
   overriding function "-" (L, R : Int16) return Int16 is
     (To_Int16 (Uint16'Mod (L) - Uint16'Mod (R))) with Inline_Always;
   overriding function "*" (L, R : Int16) return Int16 is
     (To_Int16 (Uint16'Mod (L) * Uint16'Mod (R))) with Inline_Always;
   overriding function "/" (L, R : Int16) return Int16 is
     (if R = -1 then -L
      else Int16 (Interfaces.Integer_16 (L) / Interfaces.Integer_16 (R)))
     with Pre => R /= 0, Inline_Always;
   overriding function "rem" (L, R : Int16) return Int16 is
     (if R = -1 then 0
      else Int16 (Interfaces.Integer_16 (L) rem Interfaces.Integer_16 (R)))
     with Pre => R /= 0, Inline_Always;
   function "and" (L, R : Int16) return Int16 is
     (To_Int16 (Uint16'Mod (L) and Uint16'Mod (R))) with Inline_Always;
   function "or" (L, R : Int16) return Int16 is
     (To_Int16 (Uint16'Mod (L) or Uint16'Mod (R))) with Inline_Always;
   function "xor" (L, R : Int16) return Int16 is
     (To_Int16 (Uint16'Mod (L) xor Uint16'Mod (R))) with Inline_Always;
   function "not" (X : Int16) return Int16 is
     (To_Int16 (not Uint16'Mod (X))) with Inline_Always;

   overriding function "-" (X : Int8) return Int8 is
     (To_Int8 (-Uint8'Mod (X))) with Inline_Always;
   overriding function "+" (L, R : Int8) return Int8 is
     (To_Int8 (Uint8'Mod (L) + Uint8'Mod (R))) with Inline_Always;
   overriding function "-" (L, R : Int8) return Int8 is
     (To_Int8 (Uint8'Mod (L) - Uint8'Mod (R))) with Inline_Always;
   overriding function "*" (L, R : Int8) return Int8 is
     (To_Int8 (Uint8'Mod (L) * Uint8'Mod (R))) with Inline_Always;
   overriding function "/" (L, R : Int8) return Int8 is
     (if R = -1 then -L
      else Int8 (Interfaces.Integer_8 (L) / Interfaces.Integer_8 (R)))
     with Pre => R /= 0, Inline_Always;
   overriding function "rem" (L, R : Int8) return Int8 is
     (if R = -1 then 0
      else Int8 (Interfaces.Integer_8 (L) rem Interfaces.Integer_8 (R)))
     with Pre => R /= 0, Inline_Always;
   function "and" (L, R : Int8) return Int8 is
     (To_Int8 (Uint8'Mod (L) and Uint8'Mod (R))) with Inline_Always;
   function "or" (L, R : Int8) return Int8 is
     (To_Int8 (Uint8'Mod (L) or Uint8'Mod (R))) with Inline_Always;
   function "xor" (L, R : Int8) return Int8 is
     (To_Int8 (Uint8'Mod (L) xor Uint8'Mod (R))) with Inline_Always;
   function "not" (X : Int8) return Int8 is
     (To_Int8 (not Uint8'Mod (X))) with Inline_Always;

   overriding function "-" (X : Int) return Int is
     (To_Int (-Uint'Mod (X))) with Inline_Always;
   overriding function "+" (L, R : Int) return Int is
     (To_Int (Uint'Mod (L) + Uint'Mod (R))) with Inline_Always;
   overriding function "-" (L, R : Int) return Int is
     (To_Int (Uint'Mod (L) - Uint'Mod (R))) with Inline_Always;
   overriding function "*" (L, R : Int) return Int is
     (To_Int (Uint'Mod (L) * Uint'Mod (R))) with Inline_Always;
   overriding function "/" (L, R : Int) return Int is
     (if R = -1 then -L else Int (Word_Int (L) / Word_Int (R)))
     with Pre => R /= 0, Inline_Always;
   overriding function "rem" (L, R : Int) return Int is
     (if R = -1 then 0 else Int (Word_Int (L) rem Word_Int (R)))
     with Pre => R /= 0, Inline_Always;
   function "and" (L, R : Int) return Int is
     (To_Int (Uint'Mod (L) and Uint'Mod (R))) with Inline_Always;
   function "or" (L, R : Int) return Int is
     (To_Int (Uint'Mod (L) or Uint'Mod (R))) with Inline_Always;
   function "xor" (L, R : Int) return Int is
     (To_Int (Uint'Mod (L) xor Uint'Mod (R))) with Inline_Always;
   function "not" (X : Int) return Int is
     (To_Int (not Uint'Mod (X))) with Inline_Always;

end Gada.Core.Ints;
