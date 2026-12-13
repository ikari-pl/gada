--  Gada.Async.Atomics
--
--  GCC's `__atomic` builtins, imported with the memory ordering as an
--  argument. Ada's own System.Atomic_Operations is sequentially
--  consistent only, and the scheduler's run ring needs weaker
--  orderings on the path every push and pop takes (ADR-0014, item 2).
--
--  Rules for callers:
--
--    * Pass the ordering as a static constant. With a value the
--      compiler cannot see, GCC falls back to Seq_Cst.
--    * Give Compare_Exchange a failure ordering of Acquire or
--      stronger, never Relaxed. GNAT-LLVM, which compiles this code
--      for the model checker (tools/modelcheck), turns a Relaxed
--      failure ordering into Seq_Cst on both sides, so the checked
--      code would be stronger than the shipped code.
--    * The object must be aliased and as wide as the operation: 4
--      bytes for the `_4` operations, 8 for the `_8` ones.
--
--  The `_8` operations assume a target with 64-bit atomics, which
--  holds on the hosted targets of ADR-0007 (amd64, aarch64).

with Interfaces; use Interfaces;
with System;

package Gada.Async.Atomics with Pure is

   subtype Mem_Model is Integer range 0 .. 5;
   Relaxed : constant Mem_Model := 0;
   Acquire : constant Mem_Model := 2;
   Release : constant Mem_Model := 3;
   Acq_Rel : constant Mem_Model := 4;
   Seq_Cst : constant Mem_Model := 5;

   function Load_4
     (Ptr : System.Address; Model : Mem_Model) return Unsigned_32
     with Import, Convention => Intrinsic,
          External_Name => "__atomic_load_4";

   procedure Store_4
     (Ptr : System.Address; Value : Unsigned_32; Model : Mem_Model)
     with Import, Convention => Intrinsic,
          External_Name => "__atomic_store_4";

   --  True when the object held Expected.all and now holds Desired.
   --  Otherwise Expected.all receives what the object held.
   function Compare_Exchange_4
     (Ptr           : System.Address;
      Expected      : System.Address;
      Desired       : Unsigned_32;
      Weak          : Boolean;
      Success_Model : Mem_Model;
      Failure_Model : Mem_Model) return Boolean
     with Import, Convention => Intrinsic,
          External_Name => "__atomic_compare_exchange_4";

   --  Both return the value the object held before.
   function Fetch_Add_4
     (Ptr : System.Address; Value : Unsigned_32; Model : Mem_Model)
      return Unsigned_32
     with Import, Convention => Intrinsic,
          External_Name => "__atomic_fetch_add_4";

   function Fetch_Sub_4
     (Ptr : System.Address; Value : Unsigned_32; Model : Mem_Model)
      return Unsigned_32
     with Import, Convention => Intrinsic,
          External_Name => "__atomic_fetch_sub_4";

   function Exchange_4
     (Ptr : System.Address; Value : Unsigned_32; Model : Mem_Model)
      return Unsigned_32
     with Import, Convention => Intrinsic,
          External_Name => "__atomic_exchange_4";

   function Load_8
     (Ptr : System.Address; Model : Mem_Model) return Unsigned_64
     with Import, Convention => Intrinsic,
          External_Name => "__atomic_load_8";

   procedure Store_8
     (Ptr : System.Address; Value : Unsigned_64; Model : Mem_Model)
     with Import, Convention => Intrinsic,
          External_Name => "__atomic_store_8";

   function Compare_Exchange_8
     (Ptr           : System.Address;
      Expected      : System.Address;
      Desired       : Unsigned_64;
      Weak          : Boolean;
      Success_Model : Mem_Model;
      Failure_Model : Mem_Model) return Boolean
     with Import, Convention => Intrinsic,
          External_Name => "__atomic_compare_exchange_8";

   function Exchange_8
     (Ptr : System.Address; Value : Unsigned_64; Model : Mem_Model)
      return Unsigned_64
     with Import, Convention => Intrinsic,
          External_Name => "__atomic_exchange_8";

   --  A full barrier. Needed where one thread stores to A and then
   --  loads B while another stores to B and then loads A, and at
   --  least one of them must see the other's store: with weaker
   --  orderings on the stores, a load that follows is not enough.
   procedure Fence (Model : Mem_Model)
     with Import, Convention => Intrinsic,
          External_Name => "__atomic_thread_fence";

end Gada.Async.Atomics;
