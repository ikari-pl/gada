package body Platform is

   function Verifier_Thread_Create
     (Attr  : Arg_Ptr;
      Start : Thread_Fn;
      Arg   : Arg_Ptr) return Interfaces.C.int
     with Import, Convention => C,
          External_Name => "__VERIFIER_thread_create";

   function Verifier_Thread_Join (T : Interfaces.C.long) return Arg_Ptr
     with Import, Convention => C, External_Name => "__VERIFIER_thread_join";

   procedure Verifier_Assert_Fail
     (Expr : Msg_T;
      File : Msg_T;
      Line : Interfaces.C.int)
     with Import, Convention => C, External_Name => "__VERIFIER_assert_fail",
          No_Return;

   procedure Fail (Line : Interfaces.C.int) is
   begin
      Verifier_Assert_Fail (Msg_Expr, Msg_File, Line);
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

end Platform;
