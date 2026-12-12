package body Platform is

   use type Interfaces.C.int;

   subtype pthread_t is Interfaces.C.unsigned_long;

   function pthread_create
     (Thread : access pthread_t;
      Attr   : Arg_Ptr;
      Start  : Thread_Fn;
      Arg    : Arg_Ptr) return Interfaces.C.int
     with Import, Convention => C, External_Name => "pthread_create";

   function pthread_join
     (Thread : pthread_t; Ret : Arg_Ptr) return Interfaces.C.int
     with Import, Convention => C, External_Name => "pthread_join";

   procedure Assert_Fail
     (Expr : Msg_T;
      File : Msg_T;
      Line : Interfaces.C.unsigned;
      Func : Msg_T)
     with Import, Convention => C, External_Name => "__assert_fail",
          No_Return;

   procedure Fail (Line : Interfaces.C.int) is
   begin
      Assert_Fail (Msg_Expr, Msg_File, Interfaces.C.unsigned (Line), Msg_Func);
   end Fail;

   function Spawn (Start : Thread_Fn; Arg : Arg_Ptr) return Thread_Id is
      Id : aliased pthread_t;
   begin
      if pthread_create (Id'Access, null, Start, Arg) /= 0 then
         Fail (200);
      end if;
      return Thread_Id (Id);
   end Spawn;

   procedure Join (T : Thread_Id) is
   begin
      if pthread_join (pthread_t (T), null) /= 0 then
         Fail (201);
      end if;
   end Join;

end Platform;
