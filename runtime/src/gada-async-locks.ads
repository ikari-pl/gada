--  Gada.Async.Locks
--
--  A short lock for the scheduler's own shared lists: the global run
--  queue and the list of idle workers (ADR-0014, items 2 and 4). One
--  compare-and-swap to take when free, one exchange to give back, and
--  a sleep on the lock's word (Gada.Async.Futex) when another thread
--  holds it. The three-state design is Ulrich Drepper's ("Futexes Are
--  Tricky", 2011, mutex 3).
--
--  Not for general use: no owner check, not recursive, no fairness,
--  and a goroutine must never park while it holds one.
--
--  Checked with GenMC (`make modelcheck`); see Gada.Async.Run_Ring
--  for what that asks of this code.

with Interfaces; use Interfaces;

package Gada.Async.Locks with Preelaborate is

   type Lock is limited private;

   --  Marks the lock free. Not safe while any thread uses it.
   procedure Reset (L : in out Lock);

   procedure Acquire (L : in out Lock);
   procedure Release (L : in out Lock);

private

   Free      : constant Unsigned_32 := 0;
   Held      : constant Unsigned_32 := 1;  --  and nobody waits
   Contended : constant Unsigned_32 := 2;  --  held; somebody may wait

   type Lock is limited record
      Word : aliased Unsigned_32;
   end record;

end Gada.Async.Locks;
