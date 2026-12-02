--  Body of Gada.Std.Any_Values — see spec for the Go-semantics contract.

with Gada.Std.Strconv;

package body Gada.Std.Any_Values is

   use Ada.Strings.Unbounded;
   use type Interfaces.Unsigned_64;
   use type Gada.Std.Errors.Error_Access;

   --  Go's spelling of each dynamic type, for assertion messages.
   function Go_Name (V : Any_Value) return String is
     (case V.T is
         when Nil_Type     => "nil",
         when Int_Type     => "int",
         when Int8_Type    => "int8",
         when Int16_Type   => "int16",
         when Int32_Type   => "int32",
         when Int64_Type   => "int64",
         when Uint_Type    => "uint",
         when Uint8_Type   => "uint8",
         when Uint16_Type  => "uint16",
         when Uint32_Type  => "uint32",
         when Uint64_Type  => "uint64",
         when Uintptr_Type => "uintptr",
         when Float64_Type => "float64",
         when Bool_Type    => "bool",
         when String_Type  => "string",
         when Error_Type   =>
           (if V.Err.all in Runtime_Error'Class then "runtime.Error"
            else "*errors.errorString"));

   function Signed (T : Dynamic_Type; X : Long_Long_Integer)
     return Any_Value is ((T => T, Int_Val => X, others => <>));

   function Unsigned (T : Dynamic_Type; X : Interfaces.Unsigned_64)
     return Any_Value is ((T => T, Uint_Val => X, others => <>));

   function Type_Of (V : Any_Value) return Dynamic_Type is (V.T);

   function Is_Nil (V : Any_Value) return Boolean is (V.T = Nil_Type);

   function Has_Type (V : Any_Value; T : Dynamic_Type) return Boolean is
     (V.T = T);

   function To_Any (X : Gada.Core.Ints.Int) return Any_Value is
     (Signed (Int_Type, Long_Long_Integer (X)));
   function To_Any (X : Gada.Core.Ints.Int8) return Any_Value is
     (Signed (Int8_Type, Long_Long_Integer (X)));
   function To_Any (X : Gada.Core.Ints.Int16) return Any_Value is
     (Signed (Int16_Type, Long_Long_Integer (X)));
   function To_Any (X : Gada.Core.Ints.Int32) return Any_Value is
     (Signed (Int32_Type, Long_Long_Integer (X)));
   function To_Any (X : Gada.Core.Ints.Int64) return Any_Value is
     (Signed (Int64_Type, Long_Long_Integer (X)));
   function To_Any (X : Gada.Core.Ints.Uint) return Any_Value is
     (Unsigned (Uint_Type, Interfaces.Unsigned_64 (X)));
   function To_Any (X : Gada.Core.Ints.Uint16) return Any_Value is
     (Unsigned (Uint16_Type, Interfaces.Unsigned_64 (X)));
   function To_Any (X : Gada.Core.Ints.Uint32) return Any_Value is
     (Unsigned (Uint32_Type, Interfaces.Unsigned_64 (X)));
   function To_Any (X : Gada.Core.Ints.Uint64) return Any_Value is
     (Unsigned (Uint64_Type, Interfaces.Unsigned_64 (X)));
   function To_Any (X : Gada.Core.Ints.Uintptr) return Any_Value is
     (Unsigned (Uintptr_Type, Interfaces.Unsigned_64 (X)));
   function To_Any (X : Character) return Any_Value is
     (Unsigned (Uint8_Type, Character'Pos (X)));
   function To_Any (X : Long_Float) return Any_Value is
     ((T => Float64_Type, Flt_Val => X, others => <>));
   function To_Any (X : Boolean) return Any_Value is
     ((T => Bool_Type, Bool_Val => X, others => <>));
   function To_Any (X : String) return Any_Value is
     ((T => String_Type, Str_Val => To_Unbounded_String (X), others => <>));
   function To_Any (X : Gada.Std.Errors.Error_Access) return Any_Value is
     (if X = null then Nil_Value
      else (T => Error_Type, Err => X, others => <>));

   function From_Runtime_Error (Text : String) return Any_Value is
      E : constant Gada.Std.Errors.Error_Access := new Runtime_Error;
   begin
      Gada.Std.Errors.Make_Base (Gada.Std.Errors.Error (E.all), Text, null);
      return To_Any (E);
   end From_Runtime_Error;

   function Panic_Value (V : Any_Value) return Any_Value is
   begin
      if Is_Nil (V) then
         return From_Runtime_Error
           ("runtime error: panic called with nil argument");
      end if;
      return V;
   end Panic_Value;

   overriding function "=" (L, R : Any_Value) return Boolean is
     (L.T = R.T
      and then
        (case L.T is
            when Nil_Type => True,
            when Int_Type .. Int64_Type => L.Int_Val = R.Int_Val,
            when Uint_Type .. Uintptr_Type => L.Uint_Val = R.Uint_Val,
            when Float64_Type => L.Flt_Val = R.Flt_Val,
            when Bool_Type => L.Bool_Val = R.Bool_Val,
            when String_Type => L.Str_Val = R.Str_Val,
            when Error_Type => L.Err = R.Err));

   --  X'Image without the blank Ada puts before a non-negative number.
   function Trim (S : String) return String is
     (if S (S'First) = ' ' then S (S'First + 1 .. S'Last) else S);

   function Image (V : Any_Value) return String is
     (case V.T is
         when Nil_Type => "<nil>",
         when Int_Type .. Int64_Type => Trim (V.Int_Val'Image),
         when Uint_Type .. Uintptr_Type => Trim (V.Uint_Val'Image),
         when Float64_Type => Gada.Std.Strconv.Format_Float (V.Flt_Val),
         when Bool_Type => (if V.Bool_Val then "true" else "false"),
         when String_Type => To_String (V.Str_Val),
         when Error_Type => Gada.Std.Errors.Message (V.Err.all));

   --  Raise Go's failed-assertion panic unless V's dynamic type is T.
   procedure Expect (V : Any_Value; T : Dynamic_Type; Go_T : String);
   procedure Expect (V : Any_Value; T : Dynamic_Type; Go_T : String) is
   begin
      if V.T /= T then
         raise Constraint_Error
           with "interface conversion: interface {} is " & Go_Name (V)
                & ", not " & Go_T;
      end if;
   end Expect;

   function As_Int (V : Any_Value) return Gada.Core.Ints.Int is
   begin
      Expect (V, Int_Type, "int");
      return Gada.Core.Ints.Int (V.Int_Val);
   end As_Int;

   function As_Int8 (V : Any_Value) return Gada.Core.Ints.Int8 is
   begin
      Expect (V, Int8_Type, "int8");
      return Gada.Core.Ints.Int8 (V.Int_Val);
   end As_Int8;

   function As_Int16 (V : Any_Value) return Gada.Core.Ints.Int16 is
   begin
      Expect (V, Int16_Type, "int16");
      return Gada.Core.Ints.Int16 (V.Int_Val);
   end As_Int16;

   function As_Int32 (V : Any_Value) return Gada.Core.Ints.Int32 is
   begin
      Expect (V, Int32_Type, "int32");
      return Gada.Core.Ints.Int32 (V.Int_Val);
   end As_Int32;

   function As_Int64 (V : Any_Value) return Gada.Core.Ints.Int64 is
   begin
      Expect (V, Int64_Type, "int64");
      return Gada.Core.Ints.Int64 (V.Int_Val);
   end As_Int64;

   function As_Uint (V : Any_Value) return Gada.Core.Ints.Uint is
   begin
      Expect (V, Uint_Type, "uint");
      return Gada.Core.Ints.Uint (V.Uint_Val);
   end As_Uint;

   function As_Uint16 (V : Any_Value) return Gada.Core.Ints.Uint16 is
   begin
      Expect (V, Uint16_Type, "uint16");
      return Gada.Core.Ints.Uint16 (V.Uint_Val);
   end As_Uint16;

   function As_Uint32 (V : Any_Value) return Gada.Core.Ints.Uint32 is
   begin
      Expect (V, Uint32_Type, "uint32");
      return Gada.Core.Ints.Uint32 (V.Uint_Val);
   end As_Uint32;

   function As_Uint64 (V : Any_Value) return Gada.Core.Ints.Uint64 is
   begin
      Expect (V, Uint64_Type, "uint64");
      return Gada.Core.Ints.Uint64 (V.Uint_Val);
   end As_Uint64;

   function As_Uintptr (V : Any_Value) return Gada.Core.Ints.Uintptr is
   begin
      Expect (V, Uintptr_Type, "uintptr");
      return Gada.Core.Ints.Uintptr (V.Uint_Val);
   end As_Uintptr;

   function As_Byte (V : Any_Value) return Character is
   begin
      Expect (V, Uint8_Type, "uint8");
      return Character'Val (V.Uint_Val);
   end As_Byte;

   function As_Float64 (V : Any_Value) return Long_Float is
   begin
      Expect (V, Float64_Type, "float64");
      return V.Flt_Val;
   end As_Float64;

   function As_Bool (V : Any_Value) return Boolean is
   begin
      Expect (V, Bool_Type, "bool");
      return V.Bool_Val;
   end As_Bool;

   function As_String (V : Any_Value) return String is
   begin
      Expect (V, String_Type, "string");
      return To_String (V.Str_Val);
   end As_String;

   function As_Error (V : Any_Value) return Gada.Std.Errors.Error_Access is
   begin
      if V.T /= Error_Type then
         raise Constraint_Error
           with "interface conversion: "
                & (if V.T = Nil_Type then "interface is nil, not error"
                   else Go_Name (V) & " is not error: missing method Error");
      end if;
      return V.Err;
   end As_Error;

end Gada.Std.Any_Values;
