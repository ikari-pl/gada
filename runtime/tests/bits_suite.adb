--  Bits_Suite body — see spec for test rationale.
pragma Warnings (Off, "use of an anonymous access type allocator");

with AUnit.Assertions; use AUnit.Assertions;

with Gada.Core.Bits; use Gada.Core.Bits;

package body Bits_Suite is

   overriding function Name
     (T : Bits_Test) return AUnit.Message_String is
     (AUnit.Format ("Gada.Core.Bits suite"));

   overriding procedure Register_Tests (T : in out Bits_Test) is
      use AUnit.Test_Cases.Registration;
   begin
      Register_Routine
        (T, Test_Logical'Access,
         "&, |, ^, &^ and unary ^ act on the two's-complement word");
      Register_Routine
        (T, Test_Shift_Left'Access,
         "<< follows Go's 64-bit int where the result fits Integer");
      Register_Routine
        (T, Test_Shift_Left_Overflow'Access,
         "<< whose 64-bit result does not fit Integer raises");
      Register_Routine
        (T, Test_Shift_Right'Access,
         ">> is arithmetic and saturates to 0 / -1 at the word size");
      Register_Routine
        (T, Test_Negative_Count'Access,
         "a negative shift count raises (Go: run-time panic)");
   end Register_Tests;

   procedure Test_Logical (T : in out AUnit.Test_Cases.Test_Case'Class) is
      pragma Unreferenced (T);
   begin
      Assert (Bit_And (12, 10) = 8, "12 & 10");
      Assert (Bit_Or (12, 10) = 14, "12 | 10");
      Assert (Bit_Xor (12, 10) = 6, "12 ^ 10");
      Assert (Bit_And_Not (12, 10) = 4, "12 &^ 10");
      Assert (Bit_Not (0) = -1, "^0");
      Assert (Bit_Not (5) = -6, "^5");
      Assert (Bit_And (-1, 255) = 255, "-1 & 255");
      Assert (Bit_Or (-8, 3) = -5, "-8 | 3");
      Assert (Bit_Xor (-1, 1) = -2, "-1 ^ 1");
      Assert (Bit_And_Not (-1, 1) = -2, "-1 &^ 1");
   end Test_Logical;

   procedure Test_Shift_Left (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      Assert (Shift_Left (1, 4) = 16, "1 << 4");
      Assert (Shift_Left (-3, 2) = -12, "-3 << 2");
      Assert (Shift_Left (5, 0) = 5, "5 << 0");
      Assert (Shift_Left (1, Integer'Size - 2) = 2 ** (Integer'Size - 2),
              "1 << 30 fits");
      Assert (Shift_Left (-1, Integer'Size - 1) = Integer'First,
              "-1 << 31 is MinInt32, which fits");
      Assert (Shift_Left (0, 40) = 0, "0 << 40");
      Assert (Shift_Left (2 ** 30, 34) = 0,
              "2**30 << 34 wraps to 0 in Go's 64-bit word");
      Assert (Shift_Left (-1, 64) = 0, "-1 << 64");
      Assert (Shift_Left (-1, 100) = 0, "-1 << 100");
   end Test_Shift_Left;

   procedure Test_Shift_Left_Overflow
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      procedure Expect_Raise (L, N : Integer; What : String) is
         R : Integer := 0;
      begin
         R := Shift_Left (L, N);
         Assert (False, What & " did not raise (got" & R'Image & ")");
      exception
         when Constraint_Error => null;
      end Expect_Raise;
   begin
      Expect_Raise (1, Integer'Size - 1, "1 << 31");
      Expect_Raise (3, Integer'Size - 1, "3 << 31");
      Expect_Raise (1, 40, "1 << 40");
      Expect_Raise (1, 63, "1 << 63");
      Expect_Raise (-3, 31, "-3 << 31");
   end Test_Shift_Left_Overflow;

   procedure Test_Shift_Right (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      Assert (Shift_Right (256, 4) = 16, "256 >> 4");
      Assert (Shift_Right (7, 1) = 3, "7 >> 1");
      Assert (Shift_Right (-16, 2) = -4, "-16 >> 2");
      Assert (Shift_Right (-7, 1) = -4, "-7 >> 1 rounds toward -inf");
      Assert (Shift_Right (-1, 5) = -1, "-1 >> 5");
      Assert (Shift_Right (Integer'Last, Integer'Size - 1) = 0,
              "MaxInt32 >> 31");
      Assert (Shift_Right (Integer'First, Integer'Size - 1) = -1,
              "MinInt32 >> 31");
      Assert (Shift_Right (9, Integer'Size) = 0, "9 >> 32");
      Assert (Shift_Right (-9, 64) = -1, "-9 >> 64");
   end Test_Shift_Right;

   procedure Test_Negative_Count
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      R : Integer := 0;
   begin
      begin
         R := Shift_Left (1, -1);
         Assert (False, "Shift_Left (1, -1) did not raise");
      exception
         when Constraint_Error => null;
      end;
      begin
         R := Shift_Right (1, -1);
         Assert (False, "Shift_Right (1, -1) did not raise");
      exception
         when Constraint_Error => null;
      end;
      Assert (R = 0, "no result escaped a raising shift");
   end Test_Negative_Count;

end Bits_Suite;
