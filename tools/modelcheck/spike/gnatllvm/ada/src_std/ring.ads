--  Variant B: same ring written with the Ada 2022 standard atomics
--  (aspect Atomic + System.Atomic_Operations.Exchange). No way to ask for a
--  memory ordering: everything is sequentially consistent.
with Interfaces; use Interfaces;
with Ring_Types; use Ring_Types;

package Ring is
   pragma Preelaborate;

   type A32 is new Unsigned_32 with Atomic;

   type Slots_T is array (Unsigned_32 range 0 .. Capacity - 1) of aliased A32
     with Atomic_Components;

   type Ring_T is limited record
      Head : aliased A32;
      Tail : aliased A32;
      Buf  : Slots_T;
   end record;

   function Put (R : in out Ring_T; V : Unsigned_32) return Boolean;
   function Get (R : in out Ring_T) return Unsigned_32;
   function Grab
     (R : in out Ring_T; Batch : not null access Batch_T) return Unsigned_32;
end Ring;
