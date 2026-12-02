--  Ints_Suite body — see spec for test rationale.

with Ada.Exceptions;
with Ada.Strings;
with Ada.Strings.Fixed;

with AUnit.Assertions; use AUnit.Assertions;

with Gada.Core.Ints; use Gada.Core.Ints;

package body Ints_Suite is

   overriding function Name
     (T : Ints_Test) return AUnit.Message_String is
     (AUnit.Format ("Gada.Core.Ints suite"));

   overriding procedure Register_Tests (T : in out Ints_Test) is
      use AUnit.Test_Cases.Registration;
   begin
      Register_Routine
        (T, Test_Signed'Access,
         "signed kinds wrap, divide and shift as Go does");
      Register_Routine
        (T, Test_Unsigned'Access,
         "unsigned kinds wrap and shift as Go does");
      Register_Routine
        (T, Test_Divide_By_Zero'Access,
         "x / 0 and x % 0 raise (Go: integer divide by zero panic)");
      Register_Routine
        (T, Test_Negative_Shift'Access,
         "a negative shift count raises (Go: run-time panic)");
   end Register_Tests;

   --  Img renders a value as Go's fmt.Println does (no leading blank),
   --  one overload per kind, so a vector compares exact decimal text
   --  and never needs a literal outside the kind's range.
   function Trim (S : String) return String is
     (Ada.Strings.Fixed.Trim (S, Ada.Strings.Left));
   function Img (X : Int) return String is (Trim (X'Image));
   function Img (X : Int8) return String is (Trim (X'Image));
   function Img (X : Int16) return String is (Trim (X'Image));
   function Img (X : Int32) return String is (Trim (X'Image));
   function Img (X : Int64) return String is (Trim (X'Image));
   function Img (X : Uint) return String is (Trim (X'Image));
   function Img (X : Uint8) return String is (Trim (X'Image));
   function Img (X : Uint16) return String is (Trim (X'Image));
   function Img (X : Uint32) return String is (Trim (X'Image));
   function Img (X : Uint64) return String is (Trim (X'Image));
   function Img (X : Uintptr) return String is (Trim (X'Image));

   --  D hides a shift count from the front end: with constant actuals
   --  the inlined Shl/Shr bodies fold away entirely and their lines
   --  would never execute, so every count goes through this call.
   function D (N : Natural) return Natural with No_Inline;
   function D (N : Natural) return Natural is (N);

   procedure Check (Got, Want, Expr : String);
   procedure Check (Got, Want, Expr : String) is
   begin
      Assert (Got = Want, Expr & " = " & Got & ", Go says " & Want);
   end Check;

   procedure Test_Signed (T : in out AUnit.Test_Cases.Test_Case'Class) is
      pragma Unreferenced (T);
   begin
      Check (Img (Int64'Last + 1), "-9223372036854775808", "Int64'Last + 1");
      Check (Img (Int64'First - 1), "9223372036854775807", "Int64'First - 1");
      Check (Img (-Int64'First), "-9223372036854775808", "-Int64'First");
      Check (Img (Int64'Last * Int64'Last), "1", "Int64'Last * Int64'Last");
      Check (Img (Int64'First / (-1)),
             "-9223372036854775808",
             "Int64'First / (-1)");
      Check (Img (Int64'First rem (-1)), "0", "Int64'First rem (-1)");
      Check (Img (Int64'(-7) / 2), "-3", "Int64'(-7) / 2");
      Check (Img (Int64'(-7) rem 2), "-1", "Int64'(-7) rem 2");
      Check (Img (Int64'(12) and 10), "8", "Int64'(12) and 10");
      Check (Img (Int64'(-8) or 3), "-5", "Int64'(-8) or 3");
      Check (Img (Int64'(-1) xor 1), "-2", "Int64'(-1) xor 1");
      Check (Img (not Int64'(5)), "-6", "not Int64'(5)");
      Check (Img (Shl (Int64'(1), D (63))),
             "-9223372036854775808",
             "Shl (Int64'(1), 63)");
      Check (Img (Shl (Int64'(1), D (64))), "0", "Shl (Int64'(1), 64)");
      Check (Img (Shr (Int64'(-8), D (1))), "-4", "Shr (Int64'(-8), 1)");
      Check (Img (Shr (Int64'(-8), D (70))), "-1", "Shr (Int64'(-8), 70)");
      Check (Img (Shr (Int64'(8), D (64))), "0", "Shr (Int64'(8), 64)");
      Check (Img (To_Int64 (5)), "5", "To_Int64 (5)");
      Check (Img (Int32'Last + 1), "-2147483648", "Int32'Last + 1");
      Check (Img (Int32'First - 1), "2147483647", "Int32'First - 1");
      Check (Img (-Int32'First), "-2147483648", "-Int32'First");
      Check (Img (Int32'Last * Int32'Last), "1", "Int32'Last * Int32'Last");
      Check (Img (Int32'First / (-1)), "-2147483648", "Int32'First / (-1)");
      Check (Img (Int32'First rem (-1)), "0", "Int32'First rem (-1)");
      Check (Img (Int32'(-7) / 2), "-3", "Int32'(-7) / 2");
      Check (Img (Int32'(-7) rem 2), "-1", "Int32'(-7) rem 2");
      Check (Img (Int32'(12) and 10), "8", "Int32'(12) and 10");
      Check (Img (Int32'(-8) or 3), "-5", "Int32'(-8) or 3");
      Check (Img (Int32'(-1) xor 1), "-2", "Int32'(-1) xor 1");
      Check (Img (not Int32'(5)), "-6", "not Int32'(5)");
      Check (Img (Shl (Int32'(1), D (31))),
             "-2147483648",
             "Shl (Int32'(1), 31)");
      Check (Img (Shl (Int32'(1), D (32))), "0", "Shl (Int32'(1), 32)");
      Check (Img (Shr (Int32'(-8), D (1))), "-4", "Shr (Int32'(-8), 1)");
      Check (Img (Shr (Int32'(-8), D (40))), "-1", "Shr (Int32'(-8), 40)");
      Check (Img (Shr (Int32'(8), D (32))), "0", "Shr (Int32'(8), 32)");
      Check (Img (Int16'Last + 1), "-32768", "Int16'Last + 1");
      Check (Img (Int16'First - 1), "32767", "Int16'First - 1");
      Check (Img (-Int16'First), "-32768", "-Int16'First");
      Check (Img (Int16'Last * Int16'Last), "1", "Int16'Last * Int16'Last");
      Check (Img (Int16'First / (-1)), "-32768", "Int16'First / (-1)");
      Check (Img (Int16'First rem (-1)), "0", "Int16'First rem (-1)");
      Check (Img (Int16'(-7) / 2), "-3", "Int16'(-7) / 2");
      Check (Img (Int16'(-7) rem 2), "-1", "Int16'(-7) rem 2");
      Check (Img (Int16'(12) and 10), "8", "Int16'(12) and 10");
      Check (Img (Int16'(-8) or 3), "-5", "Int16'(-8) or 3");
      Check (Img (Int16'(-1) xor 1), "-2", "Int16'(-1) xor 1");
      Check (Img (not Int16'(5)), "-6", "not Int16'(5)");
      Check (Img (Shl (Int16'(1), D (15))), "-32768", "Shl (Int16'(1), 15)");
      Check (Img (Shl (Int16'(1), D (16))), "0", "Shl (Int16'(1), 16)");
      Check (Img (Shr (Int16'(-8), D (1))), "-4", "Shr (Int16'(-8), 1)");
      Check (Img (Shr (Int16'(-8), D (20))), "-1", "Shr (Int16'(-8), 20)");
      Check (Img (Shr (Int16'(8), D (16))), "0", "Shr (Int16'(8), 16)");
      Check (Img (Int8'Last + 1), "-128", "Int8'Last + 1");
      Check (Img (Int8'First - 1), "127", "Int8'First - 1");
      Check (Img (-Int8'First), "-128", "-Int8'First");
      Check (Img (Int8'Last * Int8'Last), "1", "Int8'Last * Int8'Last");
      Check (Img (Int8'First / (-1)), "-128", "Int8'First / (-1)");
      Check (Img (Int8'First rem (-1)), "0", "Int8'First rem (-1)");
      Check (Img (Int8'(-7) / 2), "-3", "Int8'(-7) / 2");
      Check (Img (Int8'(-7) rem 2), "-1", "Int8'(-7) rem 2");
      Check (Img (Int8'(12) and 10), "8", "Int8'(12) and 10");
      Check (Img (Int8'(-8) or 3), "-5", "Int8'(-8) or 3");
      Check (Img (Int8'(-1) xor 1), "-2", "Int8'(-1) xor 1");
      Check (Img (not Int8'(5)), "-6", "not Int8'(5)");
      Check (Img (Shl (Int8'(1), D (7))), "-128", "Shl (Int8'(1), 7)");
      Check (Img (Shl (Int8'(1), D (8))), "0", "Shl (Int8'(1), 8)");
      Check (Img (Shr (Int8'(-8), D (1))), "-4", "Shr (Int8'(-8), 1)");
      Check (Img (Shr (Int8'(-8), D (9))), "-1", "Shr (Int8'(-8), 9)");
      Check (Img (Shr (Int8'(8), D (8))), "0", "Shr (Int8'(8), 8)");
      Check (Img (To_Int8 (Uint8'Mod (Int'(300)))),
             "44",
             "To_Int8 (Uint8'Mod (Int'(300)))");
      Check (Img (To_Int8 (Uint8'Mod (Int'(-129)))),
             "127",
             "To_Int8 (Uint8'Mod (Int'(-129)))");
      Check (Img (To_Int8 (Uint8'Mod (Int'(200)))),
             "-56",
             "To_Int8 (Uint8'Mod (Int'(200)))");
      Check (Img (Int'Last + 1), "-9223372036854775808", "Int'Last + 1");
      Check (Img (Int'First - 1), "9223372036854775807", "Int'First - 1");
      Check (Img (-Int'First), "-9223372036854775808", "-Int'First");
      Check (Img (Int'Last * Int'Last), "1", "Int'Last * Int'Last");
      Check (Img (Int'First / (-1)),
             "-9223372036854775808",
             "Int'First / (-1)");
      Check (Img (Int'First rem (-1)), "0", "Int'First rem (-1)");
      Check (Img (Int'(-7) / 2), "-3", "Int'(-7) / 2");
      Check (Img (Int'(-7) rem 2), "-1", "Int'(-7) rem 2");
      Check (Img (Int'(12) and 10), "8", "Int'(12) and 10");
      Check (Img (Int'(-8) or 3), "-5", "Int'(-8) or 3");
      Check (Img (Int'(-1) xor 1), "-2", "Int'(-1) xor 1");
      Check (Img (not Int'(5)), "-6", "not Int'(5)");
      Check (Img (Shl (Int'(1), D (63))),
             "-9223372036854775808",
             "Shl (Int'(1), 63)");
      Check (Img (Shl (Int'(1), D (64))), "0", "Shl (Int'(1), 64)");
      Check (Img (Shr (Int'(-8), D (1))), "-4", "Shr (Int'(-8), 1)");
      Check (Img (Shr (Int'(-8), D (70))), "-1", "Shr (Int'(-8), 70)");
      Check (Img (Shr (Int'(8), D (64))), "0", "Shr (Int'(8), 64)");
      Check (Img (To_Int (Uint'Last)), "-1", "To_Int (Uint'Last)");
   end Test_Signed;

   procedure Test_Unsigned (T : in out AUnit.Test_Cases.Test_Case'Class) is
      pragma Unreferenced (T);
   begin
      Check (Img (Shl (Uint64'(1), D (63))),
             "9223372036854775808",
             "Shl (Uint64'(1), 63)");
      Check (Img (Shl (Uint64'(1), D (64))), "0", "Shl (Uint64'(1), 64)");
      Check (Img (Shr (Uint64'Last, D (60))), "15", "Shr (Uint64'Last, 60)");
      Check (Img (Shr (Uint64'Last, D (64))), "0", "Shr (Uint64'Last, 64)");
      Check (Img (Shl (Uint32'(3), D (31))),
             "2147483648",
             "Shl (Uint32'(3), 31)");
      Check (Img (Shl (Uint32'(1), D (32))), "0", "Shl (Uint32'(1), 32)");
      Check (Img (Shr (Uint32'Last, D (28))), "15", "Shr (Uint32'Last, 28)");
      Check (Img (Shr (Uint32'Last, D (32))), "0", "Shr (Uint32'Last, 32)");
      Check (Img (Shl (Uint16'(3), D (15))), "32768", "Shl (Uint16'(3), 15)");
      Check (Img (Shl (Uint16'(1), D (16))), "0", "Shl (Uint16'(1), 16)");
      Check (Img (Shr (Uint16'Last, D (12))), "15", "Shr (Uint16'Last, 12)");
      Check (Img (Shr (Uint16'Last, D (16))), "0", "Shr (Uint16'Last, 16)");
      Check (Img (Shl (Uint8'(3), D (7))), "128", "Shl (Uint8'(3), 7)");
      Check (Img (Shl (Uint8'(1), D (8))), "0", "Shl (Uint8'(1), 8)");
      Check (Img (Shr (Uint8'Last, D (4))), "15", "Shr (Uint8'Last, 4)");
      Check (Img (Shr (Uint8'Last, D (8))), "0", "Shr (Uint8'Last, 8)");
      Check (Img (Shl (Uint'(3), D (63))),
             "9223372036854775808",
             "Shl (Uint'(3), 63)");
      Check (Img (Shl (Uint'(1), D (64))), "0", "Shl (Uint'(1), 64)");
      Check (Img (Shr (Uint'Last, D (60))), "15", "Shr (Uint'Last, 60)");
      Check (Img (Shr (Uint'Last, D (64))), "0", "Shr (Uint'Last, 64)");
      Check (Img (Shl (Uintptr'(3), D (63))),
             "9223372036854775808",
             "Shl (Uintptr'(3), 63)");
      Check (Img (Shl (Uintptr'(1), D (64))), "0", "Shl (Uintptr'(1), 64)");
      Check (Img (Shr (Uintptr'Last, D (60))), "15", "Shr (Uintptr'Last, 60)");
      Check (Img (Shr (Uintptr'Last, D (64))), "0", "Shr (Uintptr'Last, 64)");
      Check (Img (Uint64'Last + 1), "0", "Uint64'Last + 1");
      Check (Img (Uint8'(250) + 10), "4", "Uint8'(250) + 10");
      Check (Img (Uint64'(0) - 1), "18446744073709551615", "Uint64'(0) - 1");
      Check (Img (Uint8'Mod (Int'(-1))), "255", "Uint8'Mod (Int'(-1))");
   end Test_Unsigned;

   --  Division and remainder by zero keep Ada's Division_Check, so the
   --  Constraint_Error is Go's "integer divide by zero" panic
   --  (ADR-0012 decision 5). One probe per signed kind's "/" and "rem".
   procedure Test_Divide_By_Zero
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Zero : constant Int := Int'Value ("0");
      generic
         type K is range <>;
         with function Op (L, R : K) return K;
         What : String;
      procedure Expect_Raise;
      procedure Expect_Raise is
         Z : constant K := K (Zero);
      begin
         declare
            R : constant K := Op (1, Z);
         begin
            Assert (False, What & " by zero returned" & R'Image);
         end;
      exception
         when Constraint_Error =>
            null;
      end Expect_Raise;
      procedure D64 is new Expect_Raise (Int64, "/", "Int64 /");
      procedure R64 is new Expect_Raise (Int64, "rem", "Int64 rem");
      procedure D32 is new Expect_Raise (Int32, "/", "Int32 /");
      procedure R32 is new Expect_Raise (Int32, "rem", "Int32 rem");
      procedure D16 is new Expect_Raise (Int16, "/", "Int16 /");
      procedure R16 is new Expect_Raise (Int16, "rem", "Int16 rem");
      procedure D8 is new Expect_Raise (Int8, "/", "Int8 /");
      procedure R8 is new Expect_Raise (Int8, "rem", "Int8 rem");
      procedure D is new Expect_Raise (Int, "/", "Int /");
      procedure R is new Expect_Raise (Int, "rem", "Int rem");
   begin
      D64; R64; D32; R32; D16; R16; D8; R8; D; R;
   end Test_Divide_By_Zero;

   --  Shift_Count: a signed count capped at 64, or Go's "negative
   --  shift amount" for a negative one (the text the program reports).
   function Count_Of (N : Int64) return Int64 with No_Inline;
   function Count_Of (N : Int64) return Int64 is (N);

   procedure Check_Shift_Count;
   procedure Check_Shift_Count is
   begin
      Assert (Shift_Count (Count_Of (3)) = 3, "Shift_Count (3)");
      Assert (Shift_Count (Count_Of (1000)) = 64, "Shift_Count caps at 64");
      Assert (Shift_Count (Int32 (Count_Of (5))) = 5, "Int32 count");
      Assert (Shift_Count (Int16 (Count_Of (6))) = 6, "Int16 count");
      Assert (Shift_Count (Int8 (Count_Of (7))) = 7, "Int8 count");
      Assert (Shift_Count (Int (Count_Of (8))) = 8, "Int count");
      declare
         N : Natural;
      begin
         N := Shift_Count (Int (Count_Of (-1)));
         Assert (False, "Shift_Count (-1) returned" & N'Image);
      exception
         when E : Constraint_Error =>
            Assert (Ada.Exceptions.Exception_Message (E)
                    = "negative shift amount",
                    "Go's text: " & Ada.Exceptions.Exception_Message (E));
      end;
   end Check_Shift_Count;

   procedure Test_Negative_Shift
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Minus_One : constant Integer := Integer'Value ("-1");
   begin
      declare
         R : constant Int := Shl (Int'(1), Minus_One);
      begin
         Assert (False, "Shl by -1 returned" & R'Image);
      end;
   exception
      when Constraint_Error =>
         Check_Shift_Count;
   end Test_Negative_Shift;

end Ints_Suite;
