--  Runtime-free test harness: C-convention thread entry points, "main"
--  exported directly (no binder, no adainit).
with Interfaces.C;
with Platform; use Platform;

package Harness is
   pragma Preelaborate;

   function Owner (Arg : Arg_Ptr) return Arg_Ptr
     with Export, Convention => C, External_Name => "ring_owner";

   function Thief (Arg : Arg_Ptr) return Arg_Ptr
     with Export, Convention => C, External_Name => "ring_thief";

   function Main return Interfaces.C.int
     with Export, Convention => C, External_Name => "main";
end Harness;
