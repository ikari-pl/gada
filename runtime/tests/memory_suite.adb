--  Memory_Suite body — exercises Gada.Core.Memory's full surface.
--
--  Initialize is called at the start of every test (libgc's GC_init
--  is documented as idempotent, so repeated calls across tests are
--  safe and match real-world startup-then-everything-allocates flow).

with AUnit.Assertions;

with Ada.Unchecked_Deallocation;
with System;
with System.Storage_Elements;
use type System.Address;

with Gada.Core.Memory;
with Gada.Core.Memory.Observers;
with Gada.Core.Memory.Pools;
with Gada.Core.Memory.Stacks;
with Gc_Root_Helpers; use Gc_Root_Helpers;

package body Memory_Suite is

   use type System.Storage_Elements.Storage_Count;

   --  ## Collector roots — see Gc_Root_Helpers for the method.

   Unreachable_Refs : Ref_Array;
   Rooted_Refs      : Ref_Array;
   Pool_Refs        : Ref_Array;
   Task_Refs        : Ref_Array;

   --  Allocate and watch N_Cells cells, keeping no reference to them.
   procedure Watch_Unreachable;
   procedure Watch_Unreachable is
      Cells : Addr_Array;
   begin
      Fill (Cells, Unreachable_Refs);
   end Watch_Unreachable;

   --  A cell held by a library-level variable (a static root).
   --  Volatile: nothing in this unit reads the variable between the
   --  two stores the test makes, so at -O2 the compiler would drop the
   --  first one and the cell would have no root at all.
   Kept_Cell : System.Address := System.Null_Address with Volatile;

   procedure Test_Allocate_Returns_Nonnull
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Addr : System.Address;
   begin
      Gada.Core.Memory.Initialize;
      Addr := Gada.Core.Memory.Allocate (1024);
      AUnit.Assertions.Assert
        (Addr /= System.Null_Address,
         "Gada.Core.Memory.Allocate returned Null_Address (out of memory?)");
   end Test_Allocate_Returns_Nonnull;

   procedure Test_Allocate_Atomic_Returns_Nonnull
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Addr : System.Address;
   begin
      Gada.Core.Memory.Initialize;
      Addr := Gada.Core.Memory.Allocate_Atomic (4096);
      AUnit.Assertions.Assert
        (Addr /= System.Null_Address,
         "Gada.Core.Memory.Allocate_Atomic returned Null_Address"
         & " (out of memory?)");
   end Test_Allocate_Atomic_Returns_Nonnull;

   procedure Test_Stress_1M_Allocs
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      use System.Storage_Elements;

      N_Allocs   : constant := 1_000_000;
      Alloc_Size : constant Storage_Count := 64;

      --  Working-set ceiling: 2 * (N_Allocs * Alloc_Size) = 128 MB.
      --  libgc's heap-capacity grows as alloc demand spikes and is
      --  retained after Collect, but conservative scanning + atomic
      --  allocation should keep the steady-state working set well
      --  below 2x the cumulative allocation total. If we ever exceed
      --  this ceiling, libgc is leaking or our binding is wrong.
      Max_Heap : constant Storage_Count :=
        2 * Storage_Count (N_Allocs) * Alloc_Size;

      Pre_Heap  : Storage_Count;
      Peak_Heap : Storage_Count;
      Post_Heap : Storage_Count;
      Addr      : System.Address;
      pragma Unreferenced (Addr);
   begin
      Gada.Core.Memory.Initialize;
      Pre_Heap := Gada.Core.Memory.Heap_Size;

      --  Stress: allocate N_Allocs atomic regions, dropping the
      --  reference each time. libgc decides when to collect; we
      --  do not call Collect inside the loop so the test exercises
      --  libgc's own automatic-collection trigger heuristics.
      for I in 1 .. N_Allocs loop
         Addr := Gada.Core.Memory.Allocate_Atomic (Alloc_Size);
      end loop;

      Peak_Heap := Gada.Core.Memory.Heap_Size;

      --  Force a full cycle to make collection observable. After
      --  this, the heap capacity is libgc's choice; the assertion
      --  below pins the upper bound.
      Gada.Core.Memory.Collect;
      Post_Heap := Gada.Core.Memory.Heap_Size;

      AUnit.Assertions.Assert
        (Peak_Heap >= Pre_Heap,
         "Heap_Size did not grow under 1M-alloc load (libgc broken?)");

      AUnit.Assertions.Assert
        (Post_Heap <= Max_Heap,
         "Heap_Size after Collect exceeds 2x the cumulative-alloc"
         & " ceiling — libgc is leaking or the binding is wrong");
   end Test_Stress_1M_Allocs;

   procedure Test_Total_Bytes_Allocated_Monotonic
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      use System.Storage_Elements;

      Pre_Bytes  : Storage_Count;
      Post_Bytes : Storage_Count;
      Addr       : System.Address;
      pragma Unreferenced (Addr);
   begin
      Gada.Core.Memory.Initialize;
      Pre_Bytes := Gada.Core.Memory.Total_Bytes_Allocated;
      for I in 1 .. 1000 loop
         Addr := Gada.Core.Memory.Allocate_Atomic (256);
      end loop;
      Post_Bytes := Gada.Core.Memory.Total_Bytes_Allocated;

      --  Strict monotonic increase: 1000 × 256 B = 256 KB minimum
      --  growth (libgc may round up per slot, never down).
      AUnit.Assertions.Assert
        (Post_Bytes - Pre_Bytes >= Storage_Count (1000) * 256,
         "Total_Bytes_Allocated did not increase by at least the"
         & " sum of requested allocation sizes");
   end Test_Total_Bytes_Allocated_Monotonic;

   procedure Test_Weak_Ref_Observes_Collection
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Kept_Ref : Gada.Core.Memory.Observers.Weak_Ref;
   begin
      Gada.Core.Memory.Initialize;
      Kept_Cell := Gada.Core.Memory.Allocate (16);
      Kept_Ref := Gada.Core.Memory.Observers.Watch (Kept_Cell);
      Watch_Unreachable;
      Gada.Core.Memory.Collect;
      --  The collector is conservative: a stale copy of an address in a
      --  register may keep one or two cells, never all of them.
      AUnit.Assertions.Assert
        (Collected_Count (Unreachable_Refs) > 0,
         "no unreachable cell was reported collected — Weak_Ref cannot"
         & " observe a collection");
      AUnit.Assertions.Assert
        (not Gada.Core.Memory.Observers.Is_Collected (Kept_Ref),
         "a cell held by a library-level variable was collected");
      Kept_Cell := System.Null_Address;
   end Test_Weak_Ref_Observes_Collection;

   --  Allocate N_Cells cells reachable only from a fresh uncollectable
   --  block; returns the block.
   function Rooted_Block return System.Address;
   function Rooted_Block return System.Address is
      Block : constant System.Address :=
        Gada.Core.Memory.Allocate_Uncollectable
          (Addr_Array'Max_Size_In_Storage_Elements);
   begin
      Fill (Cells_At (Block).all, Rooted_Refs);
      return Block;
   end Rooted_Block;

   procedure Test_Uncollectable_Block_Is_A_Root
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Block            : System.Address;
      Kept, Intact     : Natural;
   begin
      Gada.Core.Memory.Initialize;
      Block := Rooted_Block;
      Gada.Core.Memory.Collect;
      Kept   := N_Cells - Collected_Count (Rooted_Refs);
      Intact := Intact_Count (Cells_At (Block).all);
      Gada.Core.Memory.Free_Uncollectable (Block);
      Gada.Core.Memory.Free_Uncollectable (System.Null_Address);
      Gada.Core.Memory.Collect;
      AUnit.Assertions.Assert
        (Kept = N_Cells and then Intact = N_Cells,
         "cells reachable only from an uncollectable block: kept"
         & Kept'Image & ", intact" & Intact'Image & " of" & N_Cells'Image);
      AUnit.Assertions.Assert
        (Collected_Count (Rooted_Refs) > 0,
         "no cell was collected after Free_Uncollectable released the"
         & " only block that referenced them");
   end Test_Uncollectable_Block_Is_A_Root;

   type Holder is record
      Cells : Addr_Array;
   end record;
   type Holder_Access is access Holder
     with Storage_Pool => Gada.Core.Memory.Pools.Scanned;
   procedure Free is new Ada.Unchecked_Deallocation (Holder, Holder_Access);

   function Pool_Holder return Holder_Access;
   function Pool_Holder return Holder_Access is
      H : constant Holder_Access := new Holder;
   begin
      Fill (H.Cells, Pool_Refs);
      return H;
   end Pool_Holder;

   procedure Test_Scanned_Pool_Keeps_Referents
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      H            : Holder_Access;
      Kept, Intact : Natural;
   begin
      Gada.Core.Memory.Initialize;
      H := Pool_Holder;
      Gada.Core.Memory.Collect;
      Kept   := N_Cells - Collected_Count (Pool_Refs);
      Intact := Intact_Count (H.Cells);
      Free (H);
      Gada.Core.Memory.Collect;
      AUnit.Assertions.Assert
        (Kept = N_Cells and then Intact = N_Cells,
         "cells reachable only from a Pools.Scanned record: kept"
         & Kept'Image & ", intact" & Intact'Image & " of" & N_Cells'Image);
      AUnit.Assertions.Assert
        (Collected_Count (Pool_Refs) > 0,
         "no cell was collected after the pool record was deallocated");
      AUnit.Assertions.Assert
        (Gada.Core.Memory.Pools.Storage_Size (Gada.Core.Memory.Pools.Scanned)
           = System.Storage_Elements.Storage_Count'Last,
         "Pools.Scanned should report an unbounded Storage_Size");
   end Test_Scanned_Pool_Keeps_Referents;

   procedure Test_Scanned_Pool_Rejects_Overalignment
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Addr   : System.Address := System.Null_Address;
      Raised : Boolean := False;
   begin
      Gada.Core.Memory.Initialize;
      begin
         Gada.Core.Memory.Pools.Allocate
           (Gada.Core.Memory.Pools.Scanned, Addr, 64,
            4 * Gada.Core.Memory.Pools.Max_Alignment);
      exception
         when Storage_Error =>
            Raised := True;
      end;
      AUnit.Assertions.Assert
        (Raised and then Addr = System.Null_Address,
         "an alignment above the collector's granule must raise"
         & " Storage_Error, not return a misaligned block");
   end Test_Scanned_Pool_Rejects_Overalignment;

   --  With the runtime's header added, more than PTRDIFF_MAX: malloc
   --  refuses it without asking the kernel for the pages (an emulated
   --  Linux, Rosetta, kills a process that asks for 2 ** 60 bytes).
   Too_Big : constant System.Storage_Elements.Storage_Count :=
     System.Storage_Elements.Storage_Count'Last;

   --  A libgc allocation may start a collection, which aborts on a thread
   --  libgc does not know; Scheduler.Spawn makes one of these on any task.
   procedure Test_Uncollectable_Stays_Out_Of_Libgc
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Before : System.Storage_Elements.Storage_Count;
      After  : System.Storage_Elements.Storage_Count;
      Blocks : Addr_Array;
      Raised : Boolean := False;
   begin
      Gada.Core.Memory.Initialize;
      Before := Gada.Core.Memory.Total_Bytes_Allocated;
      for B of Blocks loop
         B := Gada.Core.Memory.Allocate_Uncollectable (10_000);
      end loop;
      After := Gada.Core.Memory.Total_Bytes_Allocated;
      --  Not in allocation order: middle, head and tail of the list.
      for I in reverse Blocks'Range loop
         if I mod 2 = 0 then
            Gada.Core.Memory.Free_Uncollectable (Blocks (I));
         end if;
      end loop;
      for I in Blocks'Range loop
         if I mod 2 = 1 then
            Gada.Core.Memory.Free_Uncollectable (Blocks (I));
         end if;
      end loop;
      Gada.Core.Memory.Collect;
      begin
         Blocks (1) := Gada.Core.Memory.Allocate_Uncollectable (Too_Big);
      exception
         when Storage_Error =>
            Raised := True;
      end;
      AUnit.Assertions.Assert
        (After = Before,
         "Allocate_Uncollectable allocated from libgc:" & Before'Image
         & " then" & After'Image & " bytes");
      AUnit.Assertions.Assert
        (Raised, "an impossible size must raise Storage_Error");
   end Test_Uncollectable_Stays_Out_Of_Libgc;

   Small_Refs : Ref_List (1 .. Small_List);
   Big_Refs   : Ref_List (1 .. Big_List);

   --  The main task's secondary stack, in its first chunk and in one GNAT
   --  added from the heap.
   procedure Test_Secondary_Stack_Is_Scanned
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      Gada.Core.Memory.Initialize;
      declare
         Small : constant Addr_List := Secondary_Cells (Small_Refs);
         Big   : constant Addr_List := Secondary_Cells (Big_Refs);
      begin
         Gada.Core.Memory.Collect;
         AUnit.Assertions.Assert
           (Collected_Count (Small_Refs) = 0
              and then Intact_Count (Small) = Small_List,
            "lost" & Collected_Count (Small_Refs)'Image
            & " cells held by a small unconstrained result");
         AUnit.Assertions.Assert
           (Collected_Count (Big_Refs) = 0
              and then Intact_Count (Big) = Big_List,
            "lost" & Collected_Count (Big_Refs)'Image
            & " cells held by a big unconstrained result");
      end;
   end Test_Secondary_Stack_Is_Scanned;

   procedure Test_Stack_Allocate_Out_Of_Memory
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      Gada.Core.Memory.Initialize;
      AUnit.Assertions.Assert
        (Gada.Core.Memory.Stacks.Allocate (Too_Big) = System.Null_Address,
         "an impossible stack size must give Null_Address");
   end Test_Stack_Allocate_Out_Of_Memory;

   --  A plain Ada task that registers itself, keeps N_Cells cells only
   --  on its own stack, and waits at Release while the main task
   --  collects. Results come back through Release's out parameters, so
   --  the main task asserts only after the task has finished.
   task type Holder_Task is
      entry Ready;
      entry Release
        (Before, During, After : out Boolean; Intact : out Natural);
   end Holder_Task;

   task body Holder_Task is
      Cells : Addr_Array;
      Was_Before, Was_During : Boolean;
   begin
      --  Not registered yet: a no-op, which must leave the other
      --  threads' stacks in the root list.
      Gada.Core.Memory.Unregister_Thread;
      Was_Before := Gada.Core.Memory.Is_Thread_Registered;
      Gada.Core.Memory.Register_Thread;
      --  A repeated call must not link the stack twice: the collection
      --  below would then never end.
      Gada.Core.Memory.Register_Thread;
      Was_During := Gada.Core.Memory.Is_Thread_Registered;
      Fill (Cells, Task_Refs);
      accept Ready;
      accept Release
        (Before, During, After : out Boolean; Intact : out Natural)
      do
         Intact := Intact_Count (Cells);
         Before := Was_Before;
         During := Was_During;
         Gada.Core.Memory.Unregister_Thread;
         After := Gada.Core.Memory.Is_Thread_Registered;
      end Release;
   end Holder_Task;

   procedure Test_Registered_Task_Stack_Is_Scanned
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Before, During, After : Boolean;
      Intact, Kept          : Natural;
   begin
      Gada.Core.Memory.Initialize;
      --  The main thread is registered by Initialize.
      Gada.Core.Memory.Register_Thread;
      declare
         H : Holder_Task;
      begin
         H.Ready;
         Gada.Core.Memory.Collect;
         Kept := N_Cells - Collected_Count (Task_Refs);
         H.Release (Before, During, After, Intact);
      end;
      AUnit.Assertions.Assert
        (not Before and then During and then not After,
         "Is_Thread_Registered before/during/after registration:"
         & Before'Image & During'Image & After'Image);
      AUnit.Assertions.Assert
        (Kept = N_Cells and then Intact = N_Cells,
         "cells only on a registered task's stack: kept" & Kept'Image
         & ", intact" & Intact'Image & " of" & N_Cells'Image);
   end Test_Registered_Task_Stack_Is_Scanned;

   overriding procedure Register_Tests (T : in out Memory_Test) is
      use AUnit.Test_Cases.Registration;
   begin
      Register_Routine
        (T, Test_Allocate_Returns_Nonnull'Access,
         "Gada.Core.Memory.Allocate returns non-null");
      Register_Routine
        (T, Test_Allocate_Atomic_Returns_Nonnull'Access,
         "Gada.Core.Memory.Allocate_Atomic returns non-null");
      Register_Routine
        (T, Test_Stress_1M_Allocs'Access,
         "1M allocs grow heap; Heap_Size after Collect bounded by 2x ceiling");
      Register_Routine
        (T, Test_Total_Bytes_Allocated_Monotonic'Access,
         "Total_Bytes_Allocated grows by >= sum of allocation sizes");
      Register_Routine
        (T, Test_Weak_Ref_Observes_Collection'Access,
         "Weak_Ref reports collected cells, not rooted ones");
      Register_Routine
        (T, Test_Uncollectable_Block_Is_A_Root'Access,
         "an uncollectable block keeps its referents until freed");
      Register_Routine
        (T, Test_Scanned_Pool_Keeps_Referents'Access,
         "a Pools.Scanned record keeps its referents until freed");
      Register_Routine
        (T, Test_Scanned_Pool_Rejects_Overalignment'Access,
         "Pools.Scanned raises Storage_Error above its alignment");
      Register_Routine
        (T, Test_Uncollectable_Stays_Out_Of_Libgc'Access,
         "Allocate_Uncollectable never enters libgc's allocator");
      Register_Routine
        (T, Test_Secondary_Stack_Is_Scanned'Access,
         "cells only on the main task's secondary stack survive");
      Register_Routine
        (T, Test_Stack_Allocate_Out_Of_Memory'Access,
         "Stacks.Allocate returns Null_Address when out of memory");
      Register_Routine
        (T, Test_Registered_Task_Stack_Is_Scanned'Access,
         "a registered task's stack is a root; registration round-trips");
   end Register_Tests;

   overriding function Name (T : Memory_Test) return AUnit.Message_String is
      pragma Unreferenced (T);
   begin
      return AUnit.Format ("Gada.Core.Memory suite");
   end Name;

end Memory_Suite;
