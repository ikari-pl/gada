--  AUnit suite for `Gada.Core.UTF8` — Go's rune decoding for range over
--  a string. Expected values are what unicode/utf8.DecodeRuneInString
--  returns for the same bytes.

with AUnit;
with AUnit.Test_Cases;

package UTF8_Suite is

   type UTF8_Test is new AUnit.Test_Cases.Test_Case with null record;

   overriding procedure Register_Tests (T : in out UTF8_Test);
   overriding function  Name (T : UTF8_Test) return AUnit.Message_String;

   procedure Test_Valid (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Invalid (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Truncated (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Encode (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Offset_Base
     (T : in out AUnit.Test_Cases.Test_Case'Class);

end UTF8_Suite;
