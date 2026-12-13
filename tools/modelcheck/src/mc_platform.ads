--  What a model-check harness may use besides the code under test:
--  threads and a failure report, both GenMC's own. Nothing here or in
--  a harness may call the Ada runtime; GenMC stops at any function it
--  does not know.
with Interfaces; use Interfaces;
with Interfaces.C;

package MC_Platform is
   pragma Preelaborate;

   --  "void *". An access type, so that the bitcode says `ptr`.
   type Arg_Ptr is access all Unsigned_32 with Convention => C;

   type Thread_Fn is access function (Arg : Arg_Ptr) return Arg_Ptr
     with Convention => C;

   type Thread_Id is new Interfaces.C.long;

   function Spawn (Start : Thread_Fn; Arg : Arg_Ptr) return Thread_Id;
   procedure Join (T : Thread_Id);

   --  Report a violated property. Line identifies which one; GenMC
   --  prints it with the execution that led there.
   procedure Fail (Line : Interfaces.C.int) with No_Return;

end MC_Platform;
