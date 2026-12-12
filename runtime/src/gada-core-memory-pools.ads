--  Gada.Core.Memory.Pools — an Ada storage pool over
--  Gada.Core.Memory.Allocate_Uncollectable.
--
--  Blocks from Scanned are scanned for pointers like collected memory
--  but never collected: each is a root until Unchecked_Deallocation
--  returns it. Use it for an access type whose objects live outside the
--  collected heap's reachability yet hold collected pointers — the
--  scheduler's goroutine records (their spawn payload pointer) and the
--  compiler-emitted `go f(a, b)` argument records, which carry slices
--  and maps from the spawn site to a goroutine that has not started.
--  On the ordinary Ada heap those pointers are invisible to the
--  collector and their targets can be reclaimed while still live.

with System;
with System.Storage_Elements;
with System.Storage_Pools;

package Gada.Core.Memory.Pools is

   type Uncollectable_Pool is
     new System.Storage_Pools.Root_Storage_Pool with null record;

   --  Raises Storage_Error for an alignment above Max_Alignment.
   overriding procedure Allocate
     (Pool                     : in out Uncollectable_Pool;
      Storage_Address          : out System.Address;
      Size_In_Storage_Elements : System.Storage_Elements.Storage_Count;
      Alignment                : System.Storage_Elements.Storage_Count);

   overriding procedure Deallocate
     (Pool                     : in out Uncollectable_Pool;
      Storage_Address          : System.Address;
      Size_In_Storage_Elements : System.Storage_Elements.Storage_Count;
      Alignment                : System.Storage_Elements.Storage_Count);

   --  Unbounded: the blocks come from malloc.
   overriding function Storage_Size
     (Pool : Uncollectable_Pool)
      return System.Storage_Elements.Storage_Count;

   --  Allocate_Uncollectable returns blocks aligned to two words on every
   --  hosted v1 target.
   Max_Alignment : constant System.Storage_Elements.Storage_Count :=
     System.Storage_Elements."*"
       (2, System.Address'Max_Size_In_Storage_Elements);

   Scanned : Uncollectable_Pool;

end Gada.Core.Memory.Pools;
