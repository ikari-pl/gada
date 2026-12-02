--  AUnit suite for `Gada.Std.Any_Values` (Go's `any`, the value of a
--  panic that recover() returns).
--
--  Covers boxing of every modeled dynamic type, Go's `==` on interface
--  values (dynamic type and value; error identity; nil), the %v Image,
--  runtime-error values, and every type assertion on its matching and
--  a mismatching dynamic type (Go's "interface conversion" message).

with AUnit;
with AUnit.Test_Cases;

package Any_Values_Suite is

   type Any_Values_Test is
     new AUnit.Test_Cases.Test_Case with null record;

   overriding procedure Register_Tests (T : in out Any_Values_Test);
   overriding function  Name
     (T : Any_Values_Test) return AUnit.Message_String;

   procedure Test_Box_And_Assert
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Equality (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Image (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Errors (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Assert_Mismatch
     (T : in out AUnit.Test_Cases.Test_Case'Class);

end Any_Values_Suite;
