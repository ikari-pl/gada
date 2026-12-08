--  GCC __atomic builtins with explicit memory orderings, imported the way
--  GNAT's System.Atomic_Primitives does it.
with System;
with Interfaces; use Interfaces;

package Atomics is
   pragma Pure;

   subtype Mem_Model is Integer range 0 .. 5;
   Relaxed : constant Mem_Model := 0;
   Consume : constant Mem_Model := 1;
   Acquire : constant Mem_Model := 2;
   Release : constant Mem_Model := 3;
   Acq_Rel : constant Mem_Model := 4;
   Seq_Cst : constant Mem_Model := 5;

   function Load_4
     (Ptr : System.Address; Model : Mem_Model) return Unsigned_32;
   pragma Import (Intrinsic, Load_4, "__atomic_load_4");

   procedure Store_4
     (Ptr : System.Address; Value : Unsigned_32; Model : Mem_Model);
   pragma Import (Intrinsic, Store_4, "__atomic_store_4");

   function Compare_Exchange_4
     (Ptr           : System.Address;
      Expected      : System.Address;
      Desired       : Unsigned_32;
      Weak          : Boolean;
      Success_Model : Mem_Model;
      Failure_Model : Mem_Model) return Boolean;
   pragma Import (Intrinsic, Compare_Exchange_4,
                  "__atomic_compare_exchange_4");

   function Fetch_Add_4
     (Ptr : System.Address; Value : Unsigned_32; Model : Mem_Model)
      return Unsigned_32;
   pragma Import (Intrinsic, Fetch_Add_4, "__atomic_fetch_add_4");
end Atomics;
