with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Reflect.Types;
with Gada.Reflect.Registry;

package body P is

   type Point is record
      X : Gada.Core.Ints.Int;
      Y : Gada.Core.Ints.Int;
   end record;

begin
   declare
      Meta : Gada.Reflect.Types.Type_Descriptor;
   begin
      --  Celsius
      Meta := Gada.Reflect.Types.Make (Id => 1, Name => "Celsius", Kind =>
            Gada.Reflect.Types.Float_Kind);
      Gada.Reflect.Registry.Register_Type (Meta);
      --  Point
      Meta := Gada.Reflect.Types.Make (Id => 2, Name => "Point", Kind =>
            Gada.Reflect.Types.Struct_Kind);
      Gada.Reflect.Types.Add_Field (Meta, "X", Field_Type => 3);
      Gada.Reflect.Types.Add_Field (Meta, "Y", Field_Type => 3);
      Gada.Reflect.Registry.Register_Type (Meta);
      --  int
      Meta := Gada.Reflect.Types.Make (Id => 3, Name => "int", Kind =>
            Gada.Reflect.Types.Int_Kind);
      Gada.Reflect.Registry.Register_Type (Meta);
   end;
end P;
