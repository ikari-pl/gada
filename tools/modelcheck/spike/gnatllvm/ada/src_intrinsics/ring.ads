--  Bounded single-producer / multi-consumer work-stealing ring modelled on
--  Go's per-P run queue (runqput / runqget / runqgrab).
--  Variant A: GCC __atomic intrinsics with explicit memory orderings.
with Interfaces; use Interfaces;
with Ring_Types; use Ring_Types;

package Ring is
   pragma Preelaborate;

   type Slots_T is array (Unsigned_32 range 0 .. Capacity - 1)
     of aliased Unsigned_32;

   type Ring_T is limited record
      Head : aliased Unsigned_32;   --  atomic; advanced by CAS (owner+thieves)
      Tail : aliased Unsigned_32;   --  atomic; written by the owner only
      Buf  : Slots_T;               --  slots, accessed with relaxed atomics
   end record;

   --  Owner only. False when the ring is full.
   function Put (R : in out Ring_T; V : Unsigned_32) return Boolean;

   --  Owner only. 0 when the ring is empty (items are non-zero, like Go's
   --  nil g). Not an "out" parameter: GNAT-LLVM returns out scalars in an
   --  LLVM struct, and GenMC cannot interpret struct constants.
   function Get (R : in out Ring_T) return Unsigned_32;

   --  Any thread. Steals half of the items (rounded up) into Batch, returns
   --  how many were taken.
   function Grab
     (R : in out Ring_T; Batch : not null access Batch_T) return Unsigned_32;
end Ring;
