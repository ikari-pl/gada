--  The only C the program touches: thread create / join and assertion
--  failure. Two bodies: os_posix (pthread_create, pthread_join,
--  __assert_fail) and os_genmc (GenMC's __VERIFIER_* intrinsics, which is
--  what GenMC's own pthread.h / assert.h expand to).
with Interfaces; use Interfaces;
with Interfaces.C;

package Platform is
   pragma Preelaborate;

   --  "void *": an access type so that the IR uses ptr (System.Address is
   --  emitted as i64).
   type Arg_Ptr is access all Unsigned_32 with Convention => C;

   type Thread_Fn is access function (Arg : Arg_Ptr) return Arg_Ptr
     with Convention => C;

   type Thread_Id is new Interfaces.C.long;

   function Spawn (Start : Thread_Fn; Arg : Arg_Ptr) return Thread_Id;
   procedure Join (T : Thread_Id);
   procedure Fail (Line : Interfaces.C.int) with No_Return;

   --  Fixed-size NUL-padded strings, passed by reference ("const char *").
   --  Static concatenations only: an aggregate would need elaboration code.
   subtype Msg_T is String (1 .. 16);
   Z        : constant Character := ASCII.NUL;
   Msg_Expr : constant Msg_T := "taken once" & Z & Z & Z & Z & Z & Z;
   Msg_File : constant Msg_T := "harness.adb" & Z & Z & Z & Z & Z;
   Msg_Func : constant Msg_T := "ring harness" & Z & Z & Z & Z;
end Platform;
