--  Gc_Root_Helpers — shared plumbing for the collector-root tests in
--  Memory_Suite, Context_Suite and Scheduler_Suite.
--
--  A "cell" is a 16-byte collected object holding a magic number. Each
--  root test hides N_Cells cells somewhere (an uncollectable block, a
--  pool record, a task's, a context's or a goroutine's stack, a spawn
--  payload), drops every other reference, forces a collection, and asks
--  Weak_Refs which cells were reclaimed — a deterministic observation
--  (libgc clears a disappearing link during the collection itself), not
--  a hope that freed memory gets reused. Keep Ref_Arrays at library
--  level: a Weak_Ref names a small pointer-free slot, so it keeps
--  nothing alive itself, but the slot must stay reachable.

with System;

with Gada.Core.Memory;
with Gada.Core.Memory.Observers;

package Gc_Root_Helpers is

   N_Cells : constant := 64;

   type Addr_Array is array (1 .. N_Cells) of System.Address;
   type Ref_Array is array (1 .. N_Cells) of Gada.Core.Memory.Observers.Weak_Ref;

   --  Fill Cells with fresh cells and watch each one in Refs.
   procedure Fill (Cells : out Addr_Array; Refs : out Ref_Array);

   --  How many of Refs' cells the collector has reclaimed.
   function Collected_Count (Refs : Ref_Array) return Natural;

   --  How many of Cells still hold the magic Fill stored.
   function Intact_Count (Cells : Addr_Array) return Natural;

   --  Cells in an unconstrained array: GNAT returns it on the calling
   --  task's secondary stack, and a constant initialised with the call
   --  stays there.
   type Addr_List is array (Positive range <>) of System.Address;
   type Ref_List is array (Positive range <>) of Gada.Core.Memory.Observers.Weak_Ref;
   function Secondary_Cells (Refs : out Ref_List) return Addr_List;
   function Collected_Count (Refs : Ref_List) return Natural;
   function Intact_Count (Cells : Addr_List) return Natural;

   --  A small list fits a secondary stack's first chunk; a big one makes
   --  GNAT add a chunk from the heap.
   Small_List : constant := N_Cells;
   Big_List   : constant := 4_000;

   --  View the Addr_Array stored at Block.
   type Addr_Array_Access is access all Addr_Array;
   function Cells_At (Block : System.Address) return Addr_Array_Access;

end Gc_Root_Helpers;
