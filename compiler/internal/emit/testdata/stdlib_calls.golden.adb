with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Core.Panic;
with Gada.Std.Any_Values;
with Ada.Strings.Unbounded;
with Gada.Std.Errors; use type Gada.Std.Errors.Error_Access;
with Gada.Std.Bytes;
with Gada.Std.OS;
with Gada.Std.Strings;

package body P is

   package Panic_Of_Any is new Gada.Core.Panic
     (Payload_Type       => Gada.Std.Any_Values.Any_Value,
      Default            => Gada.Std.Any_Values.Nil_Value,
      Image              => Gada.Std.Any_Values.Image,
      From_Runtime_Error => Gada.Std.Any_Values.From_Runtime_Error);

   procedure F (Path : String) is
      Data : Gada.Std.Bytes.Byte_Slice := Gada.Std.Bytes.Byte_Vectors.Empty;
      Err : Gada.Std.Errors.Error_Access;
      Text : Ada.Strings.Unbounded.Unbounded_String :=
            Ada.Strings.Unbounded.To_Unbounded_String ("");
      Words : Gada.Std.Strings.String_Slice :=
            Gada.Std.Strings.String_Vectors.Empty;
      N : Gada.Core.Ints.Int;
      W : Ada.Strings.Unbounded.Unbounded_String :=
            Ada.Strings.Unbounded.To_Unbounded_String ("");
      W2 : Ada.Strings.Unbounded.Unbounded_String :=
            Ada.Strings.Unbounded.To_Unbounded_String ("");
   begin
      Gada.Std.OS.Read_File (Path, Data, Err);
      Text := Ada.Strings.Unbounded.To_Unbounded_String
            (Gada.Std.Bytes.To_String (Data));
      Words := Gada.Std.Strings.Fields (Ada.Strings.Unbounded.To_String (Text));
      N := Gada.Core.Ints.Int (Gada.Std.Strings.String_Vectors.Length (Words));
      W := Ada.Strings.Unbounded.To_Unbounded_String
            (Ada.Strings.Unbounded.To_String
            (Gada.Std.Strings.String_Vectors.Element (Words, 0 + 1)));
      W2 := Ada.Strings.Unbounded.To_Unbounded_String
            (Gada.Std.Strings.Trim_Space (Ada.Strings.Unbounded.To_String (W)));
      Gada.Std.Strings.String_Vectors.Replace_Element (Words, 0 + 1,
            Ada.Strings.Unbounded.To_Unbounded_String
            (Ada.Strings.Unbounded.To_String (W2)));
      if Err /= null then
         Panic_Of_Any.Do_Panic (Gada.Std.Any_Values.To_Any ("read failed"));
      end if;
      if (N > 0) and then (Ada.Strings.Unbounded.To_String (W2) /= "") then
         Panic_Of_Any.Do_Panic (Gada.Std.Any_Values.To_Any ("nonempty"));
      end if;
   end F;

end P;
