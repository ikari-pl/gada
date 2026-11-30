--  AUnit suite for `Gada.Core.Bits` — Go's integer bitwise operators.
--  Expected values are what `go run` prints for the same expressions
--  on a 32-bit two's-complement int (Integer'Size = 32 under GNAT).

with AUnit;
with AUnit.Test_Cases;

package Bits_Suite is

   type Bits_Test is new AUnit.Test_Cases.Test_Case with null record;

   overriding procedure Register_Tests (T : in out Bits_Test);
   overriding function  Name (T : Bits_Test) return AUnit.Message_String;

   procedure Test_Logical (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Shift_Left (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Shift_Left_Overflow
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Shift_Right (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Negative_Count
     (T : in out AUnit.Test_Cases.Test_Case'Class);

end Bits_Suite;
