--  Body of Hash_Suite — see spec for test rationale.
pragma Warnings (Off, "use of an anonymous access type allocator");

with AUnit.Assertions; use AUnit.Assertions;

with Interfaces; use Interfaces;

with Gada.Core.Hash;
with Gada.Core.Ints;

package body Hash_Suite is

   overriding function Name
     (T : Hash_Test) return AUnit.Message_String is
     (AUnit.Format ("Gada.Core.Hash suite"));

   overriding procedure Register_Tests (T : in out Hash_Test) is
      use AUnit.Test_Cases.Registration;
   begin
      Register_Routine
        (T, Test_Hash_Integer_Distinct'Access,
         "Hash_Integer maps distinct ints to distinct hashes");
      Register_Routine
        (T, Test_Hash_Integer_Stable'Access,
         "Hash_Integer is deterministic");
      Register_Routine
        (T, Test_Hash_Integer_Negative_Keys'Access,
         "Hash_Integer accepts negative keys without raising"
         & " (regression: Unsigned_64 (K) raised Constraint_Error;"
         & " caught by gnatprove on first SPARK pass)");
      Register_Routine
        (T, Test_Hash_Int_Go_Keys'Access,
         "Hash_Int hashes Go int keys like Hash_Integer, full 64-bit"
         & " range included");
      Register_Routine
        (T, Test_Hash_Boolean_Distinct'Access,
         "Hash_Boolean (False) /= Hash_Boolean (True)");
      Register_Routine
        (T, Test_Hash_Long_Float_Distinct'Access,
         "Hash_Long_Float distinguishes 1.0 from 2.0");
      Register_Routine
        (T, Test_Fibonacci_Constant_Exposed'Access,
         "Fibonacci_Constant matches Knuth's golden-ratio multiplier");
   end Register_Tests;

   procedure Test_Hash_Integer_Distinct
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      H1 : constant Unsigned_64 := Gada.Core.Hash.Hash_Integer (1);
      H2 : constant Unsigned_64 := Gada.Core.Hash.Hash_Integer (2);
      H3 : constant Unsigned_64 := Gada.Core.Hash.Hash_Integer (1_000_000);
   begin
      Assert (H1 /= H2, "Hash_Integer (1) should differ from Hash_Integer (2)");
      Assert (H1 /= H3,
              "Hash_Integer (1) should differ from Hash_Integer (1_000_000)");
      Assert (H2 /= H3,
              "Hash_Integer (2) should differ from Hash_Integer (1_000_000)");
   end Test_Hash_Integer_Distinct;

   procedure Test_Hash_Integer_Stable
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      Assert (Gada.Core.Hash.Hash_Integer (42)
              = Gada.Core.Hash.Hash_Integer (42),
              "Hash_Integer must be deterministic");
   end Test_Hash_Integer_Stable;

   --  Regression: prior to docs/adr/0008-spark-policy.md, the body did
   --  `Unsigned_64 (K) * Fibonacci_Constant`. The plain Ada conversion
   --  `Unsigned_64 (-1)` raises Constraint_Error in GNAT (RM 4.6's
   --  modular-conversion rule does not apply to value-conversions from
   --  a signed integer; that's a known GNAT trap). gnatprove flagged
   --  the missing range-check on the first SPARK pass; the body now
   --  uses `Unsigned_64'Mod (K)` which wraps deterministically. This
   --  test exercises the fix end-to-end so a future "simplify back to
   --  plain conversion" refactor fails red instead of crashing on the
   --  first negative map key.
   procedure Test_Hash_Integer_Negative_Keys
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      H_Neg_1   : Unsigned_64;
      H_Neg_Big : Unsigned_64;
      H_Pos_1   : constant Unsigned_64 := Gada.Core.Hash.Hash_Integer (1);
   begin
      H_Neg_1 := Gada.Core.Hash.Hash_Integer (-1);
      H_Neg_Big := Gada.Core.Hash.Hash_Integer (Integer'First);

      Assert (H_Neg_1 /= 0,
              "Hash_Integer (-1) should be nonzero (Unsigned_64'Mod"
              & " of -1 wraps to 2**64 - 1, * Fibonacci_Constant)");
      Assert (H_Neg_1 /= H_Pos_1,
              "Hash_Integer (-1) must differ from Hash_Integer (1) —"
              & " sign matters for the bucket index");
      Assert (H_Neg_Big /= 0,
              "Hash_Integer (Integer'First) should be nonzero —"
              & " specifically protect the Integer'First edge case"
              & " against partial-bound regressions");
   end Test_Hash_Integer_Negative_Keys;

   procedure Test_Hash_Int_Go_Keys
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      use type Gada.Core.Ints.Int;
   begin
      Assert (Gada.Core.Hash.Hash_Int (7) = Gada.Core.Hash.Hash_Integer (7),
              "Hash_Int and Hash_Integer agree on a shared value");
      Assert (Gada.Core.Hash.Hash_Int (-1)
                = Gada.Core.Hash.Hash_Integer (-1),
              "a negative key wraps the same way in both");
      Assert (Gada.Core.Hash.Hash_Int (Gada.Core.Ints.Int'First) /= 0
                and then Gada.Core.Hash.Hash_Int (Gada.Core.Ints.Int'First)
                  /= Gada.Core.Hash.Hash_Int (Gada.Core.Ints.Int'Last),
              "Int'First and Int'Last hash without raising, distinctly");
   end Test_Hash_Int_Go_Keys;

   procedure Test_Hash_Boolean_Distinct
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      Assert (Gada.Core.Hash.Hash_Boolean (False)
              /= Gada.Core.Hash.Hash_Boolean (True),
              "Hash_Boolean must split False from True");
      Assert (Gada.Core.Hash.Hash_Boolean (False) = 0,
              "Hash_Boolean (False) is 0 * Fibonacci_Constant = 0");
      Assert (Gada.Core.Hash.Hash_Boolean (True)
              = Gada.Core.Hash.Fibonacci_Constant,
              "Hash_Boolean (True) is 1 * Fibonacci_Constant");
   end Test_Hash_Boolean_Distinct;

   procedure Test_Hash_Long_Float_Distinct
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      H1 : constant Unsigned_64 := Gada.Core.Hash.Hash_Long_Float (1.0);
      H2 : constant Unsigned_64 := Gada.Core.Hash.Hash_Long_Float (2.0);
   begin
      Assert (H1 /= H2,
              "Hash_Long_Float (1.0) should differ from Hash_Long_Float (2.0)");
   end Test_Hash_Long_Float_Distinct;

   procedure Test_Fibonacci_Constant_Exposed
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      Assert
        (Gada.Core.Hash.Fibonacci_Constant = 16#9E37_79B9_7F4A_7C15#,
         "Fibonacci_Constant must equal 2^64 / phi (Knuth)");
   end Test_Fibonacci_Constant_Exposed;

end Hash_Suite;
