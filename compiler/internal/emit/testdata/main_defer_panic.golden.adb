with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Core.IO; use Gada.Core.IO;
with Gada.Core.Defer;
with Gada.Core.Panic;
with Gada.Std.Any_Values;
with Gada.Core.Process;

procedure Main is

   package Panic_Of_Any is new Gada.Core.Panic
     (Payload_Type       => Gada.Std.Any_Values.Any_Value,
      Default            => Gada.Std.Any_Values.Nil_Value,
      Image              => Gada.Std.Any_Values.Image,
      From_Runtime_Error => Gada.Std.Any_Values.From_Runtime_Error);

   procedure Rescue is
      Gada_Recover_Token : constant Natural := Panic_Of_Any.Take_Recover_Token;
   begin
      if not Gada.Std.Any_Values."=" (Panic_Of_Any.Recover (Gada_Recover_Token),
            Gada.Std.Any_Values.To_Any (Gada.Core.Ints.Int'(0))) then
         Gada.Core.IO.Print ("rescued");
         Gada.Core.IO.New_Line;
      end if;
   end Rescue;

   Gada_Panic_Base : constant Natural := Panic_Of_Any.Depth;
   Gada_Defer_Panicked : Boolean := False;

begin
   declare
      Gada_Defer_Armed_1 : Boolean := False;
      procedure Gada_Defer_Closure_1 is
      begin
         if Gada_Defer_Armed_1 then
            Panic_Of_Any.Arm_Recover (Gada_Panic_Base);
            Rescue;
            Panic_Of_Any.Disarm_Recover;
         end if;
      exception
         when E : others =>
            Panic_Of_Any.Deferred_Raise (E, Gada_Panic_Base,
                  Gada_Defer_Panicked);
            Panic_Of_Any.Disarm_Recover;
            raise;
      end Gada_Defer_Closure_1;
      Gada_Defer_1 : Gada.Core.Defer.Defer_Block (Op =>
            Gada_Defer_Closure_1'Unrestricted_Access);
   begin
      Gada_Defer_Armed_1 := True;
      Panic_Of_Any.Do_Panic (Gada.Std.Any_Values.To_Any
            (Gada.Core.Ints.Int'(42)));
   exception
      when E : others =>
         Panic_Of_Any.Capture (E);
         raise;
   end;
exception
   when E : others =>
      Panic_Of_Any.Main_Exit (E, Gada_Panic_Base, Gada_Defer_Panicked);
end Main;
