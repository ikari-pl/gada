--  Gada.Core.Memory.Libgc — thin C bindings to Boehm-Demers-Weiser
--  (https://www.hboehm.info/gc/), the v1 GADA garbage collector.
--
--  This is a *private child* of Gada.Core.Memory: only the parent
--  body and other private siblings can `with` it. Higher layers
--  (Gada.Async, Gada.Std, transpiled user code) reach the GC via
--  the GC-agnostic public surface in `gada-core-memory.ads`. The
--  private-child kind enforces that contract at compile time —
--  Ada rejects an external `with Gada.Core.Memory.Libgc;`.
--
--  No body. The pragma Import declarations *are* the body — each
--  subprogram is implemented by the foreign C function libgc
--  exports. The link path is set up in `runtime/gada_core.gpr`
--  via pkg-config; see docs/adr/0005-libgc-binding-via-pkgconfig.md.
--
--  Bindings are intentionally narrow: only the libgc entry points
--  the v1 GADA runtime currently consumes. Thread registration and
--  coroutine-stack roots go through the small C layer in
--  `gada_core_memory_roots.c` (bound at the end of this package),
--  which owns the switch protocol described there and in
--  docs/adr/0013-closure-representation.md, "Collector roots".

with Interfaces.C;
with System;

private package Gada.Core.Memory.Libgc is

   --  Allocate Size bytes of GC-traced memory. The returned
   --  region is conservatively scanned: pointers it contains
   --  keep their referents alive across collections. libgc
   --  raises a fatal handler on out-of-memory rather than
   --  returning null, so the address is always valid on return.
   function GC_Malloc
     (Size : Interfaces.C.size_t) return System.Address;
   pragma Import (C, GC_Malloc, "GC_malloc");

   --  Allocate Size bytes of pointer-free memory. Faster than
   --  GC_Malloc because the region is excluded from scanning.
   --  Use only when the allocated type's static layout is
   --  guaranteed to contain no pointers (Go int / float64 /
   --  byte and arrays/structs of those).
   function GC_Malloc_Atomic
     (Size : Interfaces.C.size_t) return System.Address;
   pragma Import (C, GC_Malloc_Atomic, "GC_malloc_atomic");

   --  Force a full collection cycle. Returns when the cycle
   --  completes. Tests use this to make collection observable;
   --  production code rarely needs it because libgc collects
   --  automatically as the heap grows.
   procedure GC_Gcollect;
   pragma Import (C, GC_Gcollect, "GC_gcollect");

   --  Current heap size in bytes (live + dead + free-list, not
   --  just live). Useful as a coarse progress signal in tests;
   --  not a precise live-set measurement.
   function GC_Get_Heap_Size return Interfaces.C.size_t;
   pragma Import (C, GC_Get_Heap_Size, "GC_get_heap_size");

   --  Cumulative bytes allocated through libgc since GC_init.
   --  Monotonically non-decreasing — collection does not reduce it.
   --  Subtract two snapshots to measure bytes-allocated-during-X.
   --  This is the bench-harness primitive for "B/op" reporting.
   function GC_Get_Total_Bytes return Interfaces.C.size_t;
   pragma Import (C, GC_Get_Total_Bytes, "GC_get_total_bytes");

   --  Clear the pointer stored at Link when Obj (the base address of a
   --  GC object) is collected. Link must not itself keep Obj alive, so
   --  it lives in pointer-free (atomic) memory. Returns GC_SUCCESS (0)
   --  on success.
   function GC_General_Register_Disappearing_Link
     (Link : System.Address;
      Obj  : System.Address) return Interfaces.C.int;
   pragma Import
     (C, GC_General_Register_Disappearing_Link,
      "GC_general_register_disappearing_link");

   --  The allocator lock (not reentrant). Held by the collector for a
   --  whole collection, so reading a disappearing link under it cannot
   --  race the collector clearing it.
   procedure GC_Alloc_Lock;
   pragma Import (C, GC_Alloc_Lock, "GC_alloc_lock");
   procedure GC_Alloc_Unlock;
   pragma Import (C, GC_Alloc_Unlock, "GC_alloc_unlock");

   --  ## gada_core_memory_roots.c

   --  GC_init + GC_allow_register_threads + the parked-stack root
   --  hook, once per process (pthread_once). Call from the main thread.
   --  Here and below, Secondary is the calling task's current secondary
   --  stack (Gada.Core.Memory.Secondary_Stack).
   procedure Gada_Initialize (Secondary : System.Address);
   pragma Import (C, Gada_Initialize, "gada_gc_initialize");

   --  GC_register_my_thread / GC_unregister_my_thread for the calling
   --  thread, plus its entry in the scanned-stack list.
   procedure Gada_Register_Thread (Secondary : System.Address);
   pragma Import (C, Gada_Register_Thread, "gada_gc_register_thread");
   procedure Gada_Unregister_Thread;
   pragma Import (C, Gada_Unregister_Thread, "gada_gc_unregister_thread");

   function Gada_Thread_Is_Registered return Interfaces.C.int;
   pragma Import
     (C, Gada_Thread_Is_Registered, "gada_gc_thread_is_registered");

   --  malloc blocks the collector scans until they are freed. Unlike
   --  GC_malloc_uncollectable, allocating one cannot start a collection,
   --  so it is safe on a thread the collector does not know.
   function Gada_Block_Allocate
     (Size : Interfaces.C.size_t) return System.Address;
   pragma Import (C, Gada_Block_Allocate, "gada_gc_block_allocate");
   procedure Gada_Block_Free (Addr : System.Address);
   pragma Import (C, Gada_Block_Free, "gada_gc_block_free");

   --  Coroutine stacks the collector scans while they are parked, each
   --  with its secondary stack (fresh, Secondary_Size bytes).
   function Gada_Stack_Allocate
     (Size           : Interfaces.C.size_t;
      Secondary      : System.Address;
      Secondary_Size : Interfaces.C.size_t) return System.Address;
   pragma Import (C, Gada_Stack_Allocate, "gada_gc_stack_allocate");
   function Gada_Stack_Secondary (Low : System.Address) return System.Address;
   pragma Import (C, Gada_Stack_Secondary, "gada_gc_stack_secondary");
   procedure Gada_Stack_Free (Low : System.Address);
   pragma Import (C, Gada_Stack_Free, "gada_gc_stack_free");
   procedure Gada_Stack_Set_Entry (Low, Entry_Point : System.Address);
   pragma Import (C, Gada_Stack_Set_Entry, "gada_gc_stack_set_entry");
   function Gada_Stack_Entry (Low : System.Address) return System.Address;
   pragma Import (C, Gada_Stack_Entry, "gada_gc_stack_entry");
   function Gada_Stack_Exit (Low : System.Address) return System.Address;
   pragma Import (C, Gada_Stack_Exit, "gada_gc_stack_exit");

   type Switch_Proc is access procedure (Target : System.Address)
     with Convention => C;

   procedure Gada_Switch
     (From      : System.Address;
      To        : System.Address;
      Do_Switch : Switch_Proc;
      Secondary : System.Address);
   pragma Import (C, Gada_Switch, "gada_gc_switch");

end Gada.Core.Memory.Libgc;
