--  Body of Any_Values_Suite — see spec for test rationale.

with Ada.Exceptions;
with AUnit.Assertions; use AUnit.Assertions;

with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Std.Any_Values; use Gada.Std.Any_Values;
with Gada.Std.Errors;

package body Any_Values_Suite is

   use type Gada.Std.Errors.Error_Access;

   --  An error whose Error() method panics: Image must let that
   --  propagate (Go's %v of such a value panics too).
   type Failing_Error is new Gada.Std.Errors.Error with null record;
   overriding function Message (E : Failing_Error) return String;
   overriding function Message (E : Failing_Error) return String is
     (raise Program_Error with "any_values_suite: Error() fails");

   overriding function Name
     (T : Any_Values_Test) return AUnit.Message_String is
     (AUnit.Format ("Gada.Std.Any_Values suite"));

   overriding procedure Register_Tests (T : in out Any_Values_Test) is
      use AUnit.Test_Cases.Registration;
   begin
      Register_Routine
        (T, Test_Box_And_Assert'Access,
         "To_Any then the matching As_* round-trips every type");
      Register_Routine
        (T, Test_Equality'Access, "= is Go's interface equality");
      Register_Routine (T, Test_Image'Access, "Image is Go's %v");
      Register_Routine
        (T, Test_Errors'Access, "errors and runtime errors box as error");
      Register_Routine
        (T, Test_Assert_Mismatch'Access,
         "a mismatched assertion raises Go's interface-conversion text");
   end Register_Tests;

   procedure Test_Box_And_Assert
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      Assert (Is_Nil (Nil_Value), "Nil_Value is nil");
      Assert (Type_Of (Nil_Value) = Nil_Type, "nil's type");
      Assert (Has_Type (To_Any (True), Bool_Type)
              and then not Has_Type (To_Any (True), Int_Type), "Has_Type");
      Assert (As_Int (To_Any (Int (-3))) = -3, "int");
      Assert (Type_Of (To_Any (Int (-3))) = Int_Type, "int type");
      Assert (As_Int8 (To_Any (Int8 (-8))) = -8, "int8");
      Assert (As_Int16 (To_Any (Int16 (16))) = 16, "int16");
      Assert (As_Int32 (To_Any (Int32 (32))) = 32, "int32");
      Assert (As_Int64 (To_Any (Int64'Last)) = Int64'Last, "int64");
      Assert (As_Uint (To_Any (Uint (7))) = 7, "uint");
      Assert (As_Uint16 (To_Any (Uint16 (16))) = 16, "uint16");
      Assert (As_Uint32 (To_Any (Uint32 (32))) = 32, "uint32");
      Assert (As_Uint64 (To_Any (Uint64'Last)) = Uint64'Last, "uint64");
      Assert (As_Uintptr (To_Any (Uintptr (9))) = 9, "uintptr");
      Assert (As_Byte (To_Any ('A')) = 'A', "byte");
      Assert (Type_Of (To_Any ('A')) = Uint8_Type, "byte is uint8");
      Assert (As_Float64 (To_Any (2.5)) = 2.5, "float64");
      Assert (As_Bool (To_Any (True)), "bool");
      Assert (As_String (To_Any ("hi")) = "hi", "string");
      Assert (not Is_Nil (To_Any ("")), "an empty string is not nil");
   end Test_Box_And_Assert;

   procedure Test_Equality (T : in out AUnit.Test_Cases.Test_Case'Class) is
      pragma Unreferenced (T);
      E1 : constant Gada.Std.Errors.Error_Access :=
        Gada.Std.Errors.New_K ("x");
      E2 : constant Gada.Std.Errors.Error_Access :=
        Gada.Std.Errors.New_K ("x");
   begin
      Assert (Nil_Value = Nil_Value, "nil == nil");
      Assert (To_Any (Int (1)) = To_Any (Int (1)), "1 == 1");
      Assert (To_Any (Int (1)) /= To_Any (Int (2)), "1 != 2");
      Assert (To_Any (Int (1)) /= To_Any (Int64 (1)),
              "int(1) != int64(1): dynamic types differ");
      Assert (To_Any (Int (0)) /= Nil_Value, "0 != nil");
      Assert (To_Any (Uint (3)) = To_Any (Uint (3)), "uint");
      Assert (To_Any (1.5) = To_Any (1.5), "float64");
      Assert (To_Any (True) /= To_Any (False), "bool");
      Assert (To_Any ("a") = To_Any ("a"), "string");
      Assert (To_Any (E1) = To_Any (E1), "same error");
      Assert (To_Any (E1) /= To_Any (E2),
              "distinct errors differ even with equal text");
   end Test_Equality;

   procedure Test_Image (T : in out AUnit.Test_Cases.Test_Case'Class) is
      pragma Unreferenced (T);
   begin
      Assert (Image (Nil_Value) = "<nil>", "nil");
      Assert (Image (To_Any (Int (42))) = "42", "positive int");
      Assert (Image (To_Any (Int (-42))) = "-42", "negative int");
      Assert (Image (To_Any (Uint64'Last)) = "18446744073709551615",
              "uint64");
      Assert (Image (To_Any ('A')) = "65", "byte prints its number");
      Assert (Image (To_Any (3.5)) = "3.5", "float64");
      Assert (Image (To_Any (True)) = "true", "true");
      Assert (Image (To_Any (False)) = "false", "false");
      Assert (Image (To_Any ("boom")) = "boom", "string as is");
      Assert (Image (To_Any (Gada.Std.Errors.New_K ("bad"))) = "bad",
              "error's text");
      declare
         Bad : constant Gada.Std.Errors.Error_Access := new Failing_Error;
      begin
         Assert (Image (To_Any (Bad)) = "", "must raise");
         Assert (False, "Image of a failing error must propagate");
      exception
         when Program_Error =>
            null;
      end;
   end Test_Image;

   procedure Test_Errors (T : in out AUnit.Test_Cases.Test_Case'Class) is
      pragma Unreferenced (T);
      E : constant Gada.Std.Errors.Error_Access :=
        Gada.Std.Errors.New_K ("e");
      R : constant Any_Value :=
        From_Runtime_Error ("runtime error: integer divide by zero");
   begin
      Assert (Is_Nil (To_Any (Gada.Std.Errors.No_Error)),
              "a nil error boxes to nil");
      Assert (As_Error (To_Any (E)) = E, "error round-trips");
      Assert (Type_Of (R) = Error_Type, "a runtime error is an error");
      Assert (Image (R) = "runtime error: integer divide by zero",
              "runtime error text");
      Assert (As_Error (R).all in Runtime_Error'Class,
              "its dynamic type is runtime.Error");
      --  panic(v): a nil v becomes Go's PanicNilError, a runtime
      --  error; any other v is itself.
      Assert (Image (Panic_Value (To_Any (Gada.Std.Errors.No_Error)))
              = "runtime error: panic called with nil argument",
              "panic of a nil error");
      Assert (As_Error (Panic_Value (Nil_Value)).all in Runtime_Error'Class,
              "panic(nil) is a runtime.Error");
      Assert (Panic_Value (To_Any (E)) = To_Any (E), "non-nil kept");
   end Test_Errors;

   --  Run Check, which must raise Constraint_Error with message Want.
   generic
      with procedure Check;
   procedure Expect_Raise (Want : String);

   procedure Expect_Raise (Want : String) is
   begin
      Check;
      Assert (False, "expected a failed assertion: " & Want);
   exception
      when E : Constraint_Error =>
         Assert (Ada.Exceptions.Exception_Message (E) = Want,
                 "got """ & Ada.Exceptions.Exception_Message (E)
                 & """, want """ & Want & """");
   end Expect_Raise;

   --  The operand of the next failing assertion.
   Operand : Any_Value;

   generic
      type R is private;
      with function Get (V : Any_Value) return R;
   procedure Getter;
   procedure Getter is
      Got : constant R := Get (Operand);
      pragma Unreferenced (Got);
   begin
      null;
   end Getter;

   procedure G_Int is new Getter (Int, As_Int);
   procedure G_Int8 is new Getter (Int8, As_Int8);
   procedure G_Int16 is new Getter (Int16, As_Int16);
   procedure G_Int32 is new Getter (Int32, As_Int32);
   procedure G_Int64 is new Getter (Int64, As_Int64);
   procedure G_Uint is new Getter (Uint, As_Uint);
   procedure G_Uint16 is new Getter (Uint16, As_Uint16);
   procedure G_Uint32 is new Getter (Uint32, As_Uint32);
   procedure G_Uint64 is new Getter (Uint64, As_Uint64);
   procedure G_Uintptr is new Getter (Uintptr, As_Uintptr);
   procedure G_Byte is new Getter (Character, As_Byte);
   procedure G_Float is new Getter (Long_Float, As_Float64);
   procedure G_Bool is new Getter (Boolean, As_Bool);
   procedure G_Err is new Getter (Gada.Std.Errors.Error_Access, As_Error);

   procedure G_String;
   procedure G_String is
   begin
      Assert (As_String (Operand) = "", "unreachable");
   end G_String;

   procedure X_Int is new Expect_Raise (G_Int);
   procedure X_Int8 is new Expect_Raise (G_Int8);
   procedure X_Int16 is new Expect_Raise (G_Int16);
   procedure X_Int32 is new Expect_Raise (G_Int32);
   procedure X_Int64 is new Expect_Raise (G_Int64);
   procedure X_Uint is new Expect_Raise (G_Uint);
   procedure X_Uint16 is new Expect_Raise (G_Uint16);
   procedure X_Uint32 is new Expect_Raise (G_Uint32);
   procedure X_Uint64 is new Expect_Raise (G_Uint64);
   procedure X_Uintptr is new Expect_Raise (G_Uintptr);
   procedure X_Byte is new Expect_Raise (G_Byte);
   procedure X_Float is new Expect_Raise (G_Float);
   procedure X_Bool is new Expect_Raise (G_Bool);
   procedure X_String is new Expect_Raise (G_String);
   procedure X_Err is new Expect_Raise (G_Err);

   procedure Test_Assert_Mismatch
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Pre : constant String := "interface conversion: interface {} is ";

      --  As_String on V names V's dynamic type Name.
      procedure Named (V : Any_Value; Name : String);
      procedure Named (V : Any_Value; Name : String) is
      begin
         Operand := V;
         X_String (Pre & Name & ", not string");
      end Named;
   begin
      Operand := To_Any ("s");
      X_Int (Pre & "string, not int");
      X_Int8 (Pre & "string, not int8");
      X_Int16 (Pre & "string, not int16");
      X_Int32 (Pre & "string, not int32");
      X_Int64 (Pre & "string, not int64");
      X_Uint (Pre & "string, not uint");
      X_Uint16 (Pre & "string, not uint16");
      X_Uint32 (Pre & "string, not uint32");
      X_Uint64 (Pre & "string, not uint64");
      X_Uintptr (Pre & "string, not uintptr");
      X_Byte (Pre & "string, not uint8");
      X_Float (Pre & "string, not float64");
      X_Bool (Pre & "string, not bool");
      X_Err ("interface conversion: string is not error: missing method"
             & " Error");
      Operand := Nil_Value;
      X_Err ("interface conversion: interface is nil, not error");
      X_Int (Pre & "nil, not int");

      Named (To_Any (Int (1)), "int");
      Named (To_Any (Int8 (1)), "int8");
      Named (To_Any (Int16 (1)), "int16");
      Named (To_Any (Int32 (1)), "int32");
      Named (To_Any (Int64 (1)), "int64");
      Named (To_Any (Uint (1)), "uint");
      Named (To_Any ('x'), "uint8");
      Named (To_Any (Uint16 (1)), "uint16");
      Named (To_Any (Uint32 (1)), "uint32");
      Named (To_Any (Uint64 (1)), "uint64");
      Named (To_Any (Uintptr (1)), "uintptr");
      Named (To_Any (1.0), "float64");
      Named (To_Any (False), "bool");
      Named (To_Any (Gada.Std.Errors.New_K ("e")), "*errors.errorString");
      Named (From_Runtime_Error ("runtime error: x"), "runtime.Error");
   end Test_Assert_Mismatch;

end Any_Values_Suite;
