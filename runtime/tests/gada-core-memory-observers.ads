--  Gada.Core.Memory.Observers — collection observers for the tests.
--
--  A Weak_Ref observes one collected object without keeping it alive, and
--  reports once the collector has reclaimed it, so a test detects a
--  collection deterministically instead of hoping the memory gets reused.
--  It lives with the tests, not in the runtime: only they need it.

package Gada.Core.Memory.Observers is

   type Weak_Ref is private;

   --  Observe Target, which must be the base address returned by
   --  Allocate or Allocate_Atomic. The Weak_Ref itself names a small
   --  collected block, so keep it where the collector scans (a stack,
   --  a library-level variable, collected memory).
   function Watch (Target : System.Address) return Weak_Ref;

   --  True once Target has been collected.
   function Is_Collected (W : Weak_Ref) return Boolean;

private

   --  Address of a pointer-free collected slot holding the observed
   --  address, registered as a disappearing link (libgc clears it).
   type Weak_Ref is new System.Address;

end Gada.Core.Memory.Observers;
