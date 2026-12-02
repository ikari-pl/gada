--  Gada.Core.Memory — GC-managed allocator interface for the GADA
--  runtime.
--
--  This is the public, GC-agnostic surface that higher layers
--  (Gada.Async, Gada.Std, transpiled Go user code) call into. The
--  current v1 implementation delegates to the Boehm-Demers-Weiser
--  conservative collector via the private child
--  Gada.Core.Memory.Libgc; the implementation is replaceable behind
--  this interface per ADRs 0003 + 0005.
--
--  Layering contract: per ADR-0002, no upward `with` and no sibling
--  `with` from `Gada.Async` / `Gada.Reflect`. This package is in
--  `Gada.Core` and may be imported by everyone above.

with System;
with System.Storage_Elements;

package Gada.Core.Memory is

   --  Initialize the collector, enable registration of further
   --  threads, and install the hook that scans parked coroutine stacks
   --  (see Gada.Core.Memory.Stacks). Call from the main thread before
   --  any other thread allocates: libgc aborts when two threads race
   --  its implicit initialisation (ADR-0013, Evidence). Idempotent: the
   --  work runs once per process.
   procedure Initialize;

   --  Register the calling thread with the collector, so a collection
   --  stops it and scans its stack (and whatever coroutine stack it is
   --  running on). Every thread that allocates collected memory or
   --  holds pointers to it must be registered; the main thread is
   --  registered by Initialize. Initializes the collector if needed.
   --  A no-op on a registered thread: calls do not nest.
   procedure Register_Thread;

   --  Undo Register_Thread. Call on the thread's own stack, before the
   --  thread ends, once it no longer holds collected pointers. A no-op
   --  on a thread that is not registered.
   procedure Unregister_Thread;

   --  True when the calling thread is registered with the collector.
   function Is_Thread_Registered return Boolean;

   --  Allocate Size bytes of GC-traced memory. Pointers in the
   --  returned region keep their referents alive across collections.
   --  libgc raises a fatal on out-of-memory rather than returning
   --  null, so the address is always valid on return. Callers
   --  type-pun the address to the appropriate access type.
   function Allocate
     (Size : System.Storage_Elements.Storage_Count) return System.Address;

   --  Allocate Size bytes of pointer-free memory. Faster than
   --  Allocate because the region is excluded from scanning.
   --  Use only for objects whose static type guarantees no pointers
   --  (Go int / float64 / byte arrays / structs of those).
   --  Misuse is a memory-safety bug: a pointer stored in an atomic
   --  region will not keep its referent alive.
   function Allocate_Atomic
     (Size : System.Storage_Elements.Storage_Count) return System.Address;

   --  Allocate Size zeroed bytes that the collector scans but never
   --  frees: pointers stored in the block keep their referents alive
   --  until Free_Uncollectable releases it. For runtime records that
   --  live outside the collected heap's reachability but hold collected
   --  pointers (a spawned goroutine's record and argument block). Unlike
   --  Allocate it never starts a collection, so any task may call it,
   --  registered or not, once Initialize has run on the main thread.
   --  Raises Storage_Error when out of memory.
   function Allocate_Uncollectable
     (Size : System.Storage_Elements.Storage_Count) return System.Address;

   --  Release a block from Allocate_Uncollectable. Null_Address is a
   --  no-op.
   procedure Free_Uncollectable (Addr : System.Address);

   --  Force a full collection cycle. Returns when the cycle completes.
   --  Tests use this to make collection observable; production code
   --  rarely needs it because libgc collects automatically as the
   --  heap grows.
   procedure Collect;

   --  Current heap size in bytes (live + dead + free-list, not just
   --  live). Useful as a coarse progress signal in tests; not a
   --  precise live-set measurement.
   function Heap_Size
     return System.Storage_Elements.Storage_Count;

   --  Cumulative bytes allocated since Initialize. Monotonically
   --  non-decreasing — Collect does not reduce it. The bench harness
   --  in `runtime/bench/` subtracts two snapshots to compute the
   --  per-iteration allocation cost ("B/op") of the unit under test.
   function Total_Bytes_Allocated
     return System.Storage_Elements.Storage_Count;

   --  ## Weak references (collection observers)
   --
   --  A Weak_Ref observes one collected object without keeping it
   --  alive, and reports once the collector has reclaimed it. Tests use
   --  it to detect a collection deterministically instead of hoping the
   --  memory gets reused.
   type Weak_Ref is private;

   --  Observe Target, which must be the base address returned by
   --  Allocate or Allocate_Atomic. The Weak_Ref itself names a small
   --  collected block, so keep it where the collector scans (a stack,
   --  a library-level variable, collected memory).
   function Watch (Target : System.Address) return Weak_Ref;

   --  True once Target has been collected.
   function Is_Collected (W : Weak_Ref) return Boolean;

private

   --  The calling task's current secondary stack, where GNAT puts results
   --  of caller-unknown size (unconstrained arrays, class-wide values).
   function Secondary_Stack return System.Address;

   --  Address of a pointer-free collected slot holding the observed
   --  address, registered as a disappearing link (libgc clears it).
   type Weak_Ref is new System.Address;

end Gada.Core.Memory;
