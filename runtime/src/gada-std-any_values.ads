--  Gada.Std.Any_Values — Go's `any` (the empty interface) as a value.
--
--  A Go `any` holds a dynamic type and a value of that type, or is nil.
--  GADA needs one wherever Go code handles a value whose type is only
--  known at run time: the value of `panic(v)`, which `recover()` hands
--  back, compares (`recover() != nil`, `r == 3`), prints
--  (`fmt.Println(r)`) and inspects with type assertions and switches
--  (`r.(error)`, `switch v := r.(type)`). The per-program
--  Gada.Core.Panic instance is instantiated over Any_Value.
--
--  Any_Value is a flat record (dynamic type tag plus one slot per kind
--  of datum) rather than a class-wide box: the scalar kinds Go code
--  panics with are a closed set GADA can name, and a flat record needs
--  no allocation and no tagged machinery. The dynamic types modeled
--  are Go's predeclared integer kinds, float64, bool, string and error
--  (any value of an error type, held as Gada.Std.Errors.Error_Access —
--  including the runtime errors a failed check raises, whose dynamic
--  type is Runtime_Error, Go's runtime.Error). Values of user-defined
--  types are not modeled yet; the compiler rejects boxing one.

with Ada.Strings.Unbounded;
with Interfaces;
with Gada.Core.Ints;
with Gada.Std.Errors;

package Gada.Std.Any_Values is

   --  The dynamic type of an Any_Value (Nil_Type: Go's nil `any`).
   type Dynamic_Type is
     (Nil_Type,
      Int_Type, Int8_Type, Int16_Type, Int32_Type, Int64_Type,
      Uint_Type, Uint8_Type, Uint16_Type, Uint32_Type, Uint64_Type,
      Uintptr_Type,
      Float64_Type, Bool_Type, String_Type, Error_Type);

   type Any_Value is private;

   --  Go's nil `any`: what recover() returns when it recovers nothing.
   Nil_Value : constant Any_Value;

   function Type_Of (V : Any_Value) return Dynamic_Type;
   function Is_Nil (V : Any_Value) return Boolean;

   --  True iff V's dynamic type is T (a type switch arm, the ok of a
   --  comma-ok assertion `v, ok := x.(T)`).
   function Has_Type (V : Any_Value; T : Dynamic_Type) return Boolean;

   --  Go's runtime.Error: the error value of a runtime panic (a failed
   --  index, a division by zero, ...). Its Message is Go's text,
   --  "runtime error: ...".
   type Runtime_Error is new Gada.Std.Errors.Error with null record;

   ---------------------------------------------------------------
   --  Boxing: the implicit conversion of a typed value to `any`.
   ---------------------------------------------------------------

   function To_Any (X : Gada.Core.Ints.Int) return Any_Value;
   function To_Any (X : Gada.Core.Ints.Int8) return Any_Value;
   function To_Any (X : Gada.Core.Ints.Int16) return Any_Value;
   function To_Any (X : Gada.Core.Ints.Int32) return Any_Value;
   function To_Any (X : Gada.Core.Ints.Int64) return Any_Value;
   function To_Any (X : Gada.Core.Ints.Uint) return Any_Value;
   function To_Any (X : Gada.Core.Ints.Uint16) return Any_Value;
   function To_Any (X : Gada.Core.Ints.Uint32) return Any_Value;
   function To_Any (X : Gada.Core.Ints.Uint64) return Any_Value;
   function To_Any (X : Gada.Core.Ints.Uintptr) return Any_Value;
   --  Go's byte (uint8) is an Ada Character in GADA.
   function To_Any (X : Character) return Any_Value;
   function To_Any (X : Long_Float) return Any_Value;
   function To_Any (X : Boolean) return Any_Value;
   function To_Any (X : String) return Any_Value;
   --  A nil error converts to the nil `any`, as in Go.
   function To_Any (X : Gada.Std.Errors.Error_Access) return Any_Value;

   --  The panic value of a runtime error whose Go text is Text: an
   --  error of dynamic type Runtime_Error.
   function From_Runtime_Error (Text : String) return Any_Value;

   --  The value panic(V) raises: V itself, or for a nil V Go's
   --  *runtime.PanicNilError (Go 1.21+), a runtime error, so that
   --  recover() never returns nil for a panic that happened.
   function Panic_Value (V : Any_Value) return Any_Value;

   ---------------------------------------------------------------
   --  Comparison and printing.
   ---------------------------------------------------------------

   --  Go's `==` on interface values: equal dynamic types and equal
   --  values (errors compare by identity, as Go's pointer-backed
   --  errors do); two nils are equal.
   overriding function "=" (L, R : Any_Value) return Boolean;

   --  Go's %v rendering (fmt.Println, the "panic: ..." report):
   --  "<nil>", the number, true/false, the string itself, the error's
   --  Error() text.
   function Image (V : Any_Value) return String;

   ---------------------------------------------------------------
   --  Type assertions `v.(T)`: each returns V's datum when V's dynamic
   --  type is T, else raises Constraint_Error with Go's message
   --  ("interface conversion: interface {} is string, not int"), which
   --  the program reports as that panic.
   ---------------------------------------------------------------

   function As_Int (V : Any_Value) return Gada.Core.Ints.Int;
   function As_Int8 (V : Any_Value) return Gada.Core.Ints.Int8;
   function As_Int16 (V : Any_Value) return Gada.Core.Ints.Int16;
   function As_Int32 (V : Any_Value) return Gada.Core.Ints.Int32;
   function As_Int64 (V : Any_Value) return Gada.Core.Ints.Int64;
   function As_Uint (V : Any_Value) return Gada.Core.Ints.Uint;
   function As_Uint16 (V : Any_Value) return Gada.Core.Ints.Uint16;
   function As_Uint32 (V : Any_Value) return Gada.Core.Ints.Uint32;
   function As_Uint64 (V : Any_Value) return Gada.Core.Ints.Uint64;
   function As_Uintptr (V : Any_Value) return Gada.Core.Ints.Uintptr;
   function As_Byte (V : Any_Value) return Character;
   function As_Float64 (V : Any_Value) return Long_Float;
   function As_Bool (V : Any_Value) return Boolean;
   function As_String (V : Any_Value) return String;
   --  `v.(error)`: any error value; a non-error (or nil) raises.
   function As_Error (V : Any_Value) return Gada.Std.Errors.Error_Access;

private

   type Any_Value is record
      T        : Dynamic_Type := Nil_Type;
      Int_Val  : Long_Long_Integer := 0;           -- signed kinds
      Uint_Val : Interfaces.Unsigned_64 := 0;      -- unsigned kinds, byte
      Flt_Val  : Long_Float := 0.0;
      Bool_Val : Boolean := False;
      Str_Val  : Ada.Strings.Unbounded.Unbounded_String;
      Err      : Gada.Std.Errors.Error_Access := null;
   end record;

   Nil_Value : constant Any_Value := (others => <>);

end Gada.Std.Any_Values;
