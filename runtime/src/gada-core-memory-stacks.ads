--  Gada.Core.Memory.Stacks — coroutine stacks the collector can see.
--
--  Gada.Async.Context runs every goroutine on its own coroutine stack
--  and switches between stacks on one OS thread. A conservative
--  collector finds pointers on stacks, so it has to scan two kinds:
--
--    * the stack a registered thread is running on right now — the
--      collector scans a thread from its stack pointer to the stack
--      bottom it has recorded, so Switch updates that bottom to the
--      cold end of the stack being entered;
--    * every stack nobody is running on (a parked or yielded goroutine,
--      and the thread's own stack while it runs a goroutine) — Switch
--      records where it left each one, and a root hook installed by
--      Gada.Core.Memory.Initialize scans them from there.
--
--  Each coroutine also gets its own GNAT secondary stack, where results
--  of caller-unknown size (String, class-wide) live. GNAT keeps one per
--  task and releases it in stack order, but the coroutines of one task
--  interleave: with a shared one, a goroutine that yields inside an
--  expression holding a String temporary has it overwritten by the next
--  goroutine. The secondary stacks are scanned like the primary ones.
--
--  The protocol (and why a switch holds the collector's lock until the
--  other side resumes) is described in runtime/src/gada_core_memory_roots.c
--  and docs/adr/0013-closure-representation.md, "Collector roots".
--
--  GC-agnostic surface: callers see stack addresses and a switch
--  callback, never a libgc name.

with System;
with System.Storage_Elements;

package Gada.Core.Memory.Stacks is

   --  Allocate a coroutine stack of Size bytes and register it with the
   --  collector. Returns its low address (the stack is [Low, Low +
   --  Size), its cold end Low + Size), or Null_Address when out of
   --  memory (Storage_Error for the secondary stack). The low address is what libco's co_derive takes and
   --  returns as the coroutine handle; Switch identifies stacks by it.
   function Allocate
     (Size : System.Storage_Elements.Storage_Count) return System.Address;

   --  Unregister and release a stack from Allocate. It must not be the
   --  stack the caller runs on.
   procedure Free (Low : System.Address);

   --  The context switch itself (libco's co_switch), called by Switch
   --  with the collector's bookkeeping already updated.
   type Switch_Procedure is access procedure (Target : System.Address)
     with Convention => C;

   --  Switch the calling thread from the stack it runs on (handle From,
   --  libco's co_active) to the stack To: a Low from Allocate, or the
   --  thread's own stack (the handle that was active at the thread's
   --  first Switch). Returns when something switches back, with the
   --  caller's secondary stack current again. On a thread the collector
   --  does not know, it does no collector bookkeeping.
   procedure Switch
     (From      : System.Address;
      To        : System.Address;
      Do_Switch : Switch_Procedure);

   --  First call on a fresh stack, before anything else: completes the
   --  Switch that entered it (releases the lock Switch took) and makes
   --  the secondary stack of Low, the stack entered, current.
   procedure Entered (Low : System.Address);

   --  The entry point Make stored for the coroutine on stack Low.
   procedure Set_Entry (Low, Entry_Point : System.Address);
   function Entry_Of (Low : System.Address) return System.Address;

   --  The handle of the stack that first switched to Low.
   function Exit_Of (Low : System.Address) return System.Address;

end Gada.Core.Memory.Stacks;
