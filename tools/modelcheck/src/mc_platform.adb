package body MC_Platform is

   function Verifier_Thread_Create
     (Attr  : Arg_Ptr;
      Start : Thread_Fn;
      Arg   : Arg_Ptr) return Interfaces.C.int
     with Import, Convention => C,
          External_Name => "__VERIFIER_thread_create";

   function Verifier_Thread_Join (T : Interfaces.C.long) return Arg_Ptr
     with Import, Convention => C, External_Name => "__VERIFIER_thread_join";

   --  "const char *" arguments: fixed strings ending in NUL, written
   --  as static concatenations because an aggregate would need
   --  elaboration code.
   subtype Text is String (1 .. 12);
   Z    : constant Character := ASCII.NUL;
   Expr : constant Text := "property" & Z & Z & Z & Z;
   File : constant Text := "modelcheck" & Z & Z;

   procedure Verifier_Assert_Fail
     (Expr : Text;
      File : Text;
      Line : Interfaces.C.int)
     with Import, Convention => C, External_Name => "__VERIFIER_assert_fail",
          No_Return;

   procedure Fail (Line : Interfaces.C.int) is
   begin
      Verifier_Assert_Fail (Expr, File, Line);
   end Fail;

   function Spawn (Start : Thread_Fn; Arg : Arg_Ptr) return Thread_Id is
   begin
      return Thread_Id (Verifier_Thread_Create (null, Start, Arg));
   end Spawn;

   procedure Join (T : Thread_Id) is
      Unused : Arg_Ptr;
   begin
      Unused := Verifier_Thread_Join (Interfaces.C.long (T));
   end Join;

end MC_Platform;
