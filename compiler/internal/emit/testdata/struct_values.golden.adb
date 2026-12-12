with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Core.IO; use Gada.Core.IO;
with Gada.Core.Process;
with Gada.Reflect.Types;
with Gada.Reflect.Registry;

procedure Main is

   type Point is record
      X : Gada.Core.Ints.Int;
      Y : Gada.Core.Ints.Int;
   end record;
   type Tick is record
      N : Gada.Core.Ints.Int;
   end record;

   P : Point := Point'(X => 1, Y => 2);
   Q : Point := Point'(3, 4);
   T : Tick := Tick'(N => 7);

begin
   declare
      Meta : Gada.Reflect.Types.Type_Descriptor;
   begin
      --  Point
      Meta := Gada.Reflect.Types.Make (Id => 1, Name => "Point", Kind =>
            Gada.Reflect.Types.Struct_Kind);
      Gada.Reflect.Types.Add_Field (Meta, "X", Field_Type => 3);
      Gada.Reflect.Types.Add_Field (Meta, "Y", Field_Type => 3);
      Gada.Reflect.Registry.Register_Type (Meta);
      --  Tick
      Meta := Gada.Reflect.Types.Make (Id => 2, Name => "Tick", Kind =>
            Gada.Reflect.Types.Struct_Kind);
      Gada.Reflect.Types.Add_Field (Meta, "N", Field_Type => 3);
      Gada.Reflect.Registry.Register_Type (Meta);
      --  int
      Meta := Gada.Reflect.Types.Make (Id => 3, Name => "int", Kind =>
            Gada.Reflect.Types.Int_Kind);
      Gada.Reflect.Registry.Register_Type (Meta);
   end;
   Gada.Core.IO.Print (P.X);
   Gada.Core.IO.Print (" ");
   Gada.Core.IO.Print (P.Y);
   Gada.Core.IO.New_Line;
   Gada.Core.IO.Print (Q.X);
   Gada.Core.IO.Print (" ");
   Gada.Core.IO.Print (Q.Y);
   Gada.Core.IO.New_Line;
   Gada.Core.IO.Print (T.N);
   Gada.Core.IO.New_Line;
exception
   when E : others =>
      Gada.Core.Process.Unhandled (E);
end Main;
