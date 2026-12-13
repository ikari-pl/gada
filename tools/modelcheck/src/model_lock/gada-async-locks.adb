--  Gada.Async.Locks for harnesses that are not about the lock: a spin
--  lock, which GenMC follows as "blocked until the word changes". The
--  real body sleeps on a futex and has a harness of its own
--  (lock_check); using it here as well would multiply the executions
--  of every harness that takes a lock by those of the lock.

with Gada.Async.Atomics;

package body Gada.Async.Locks is

   use Gada.Async;

   procedure Reset (L : in out Lock) is
   begin
      Atomics.Store_4 (L.Word'Address, Free, Atomics.Seq_Cst);
   end Reset;

   --  One exchange per attempt and nothing else. GenMC blocks a
   --  thread whose loop iteration changed no memory until something
   --  it read changes; an exchange of Held for Held changes none. A
   --  compare-and-swap would not do: on failure it writes what it
   --  found into a local, GenMC takes that for progress, and the
   --  waiting thread spins inside one execution for ever.
   procedure Acquire (L : in out Lock) is
   begin
      loop
         exit when Atomics.Exchange_4 (L.Word'Address, Held, Atomics.Acquire)
           = Free;
      end loop;
   end Acquire;

   procedure Release (L : in out Lock) is
   begin
      Atomics.Store_4 (L.Word'Address, Free, Atomics.Release);
   end Release;

end Gada.Async.Locks;
