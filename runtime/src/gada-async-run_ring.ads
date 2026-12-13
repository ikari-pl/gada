--  Gada.Async.Run_Ring
--
--  The run queue of one processor (ADR-0014, item 2): a fixed ring
--  with one owner and any number of thieves, after Go's per-P queue
--  (runqput, runqget, runqgrab in runtime/proc.go).
--
--    * The owner pushes at the tail and pops at the head. A push is
--      two loads, a store into the slot and a store of the tail; no
--      lock and no compare-and-swap.
--    * Any other thread may take half of the items with one
--      compare-and-swap on the head.
--    * Order is first in, first out.
--
--  An item is a non-zero 64-bit value; the scheduler stores the
--  address of a goroutine record. Zero means "none".
--
--  This package is checked with GenMC under weak memory models
--  (`make modelcheck`). To stay checkable it calls nothing in the Ada
--  runtime, has no scalar `out` parameters, and takes its orderings
--  from Gada.Async.Atomics; see tools/modelcheck/README.md. The
--  comments marked "modelcheck:" name lines that the check mutates to
--  show that it would notice the bug.
--
--  A ring has no default initial value (that would need elaboration
--  code): call Reset before first use, with no other thread using it.

with Interfaces; use Interfaces;

generic
   --  Number of slots: a power of two, at most 2 ** 31.
   Capacity : Unsigned_32;
package Gada.Async.Run_Ring with Preelaborate is

   subtype Item is Unsigned_64;
   No_Item : constant Item := 0;

   type Ring is limited private;

   --  Empties the ring. Not safe while any other thread uses it.
   procedure Reset (R : in out Ring);

   --  Owner only. False when the ring is full; V is then not queued.
   function Put (R : in out Ring; V : Item) return Boolean;

   --  Owner only. The oldest item, or No_Item when the ring is empty.
   function Get (R : in out Ring) return Item;

   --  Called by the owner of Into, which must be empty; From is
   --  another thread's ring. Takes half of From's items, rounded up.
   --  Returns the newest of them and leaves the others in Into, or
   --  returns No_Item when From was empty.
   function Grab (From : in out Ring; Into : in out Ring) return Item;

   --  Any thread. A snapshot: by the time the caller acts on it the
   --  ring may have changed.
   function Is_Empty (R : in out Ring) return Boolean;

private

   pragma Compile_Time_Error
     (Capacity = 0
      or else Capacity > 2 ** 31
      or else (Capacity and (Capacity - 1)) /= 0,
      "Capacity must be a power of two, at most 2 ** 31");

   Mask : constant Unsigned_32 := Capacity - 1;

   type Slots is array (Unsigned_32 range 0 .. Capacity - 1)
     of aliased Unsigned_64;

   --  Head and Tail count items ever taken and ever put, modulo
   --  2 ** 32; Tail - Head is the number queued.
   type Ring is limited record
      Head : aliased Unsigned_32;
      --  Advanced by compare-and-swap, by the owner (Get) and by
      --  thieves (Grab).
      Tail : aliased Unsigned_32;
      --  Written by the owner only.
      Buf  : Slots;
      --  A thief may read a slot while the owner overwrites it; the
      --  thief's compare-and-swap on Head then fails and it discards
      --  what it read. Hence atomic accesses, with no ordering.
   end record;

end Gada.Async.Run_Ring;
