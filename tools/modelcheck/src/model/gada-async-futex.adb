--  Gada.Async.Futex as the model checker sees it.
--
--  The real body asks the kernel. This one keeps a count of wake-ups
--  per word and has Wait spin until the count moves, which GenMC
--  treats as "blocked until another thread changes it". A waiter that
--  nobody wakes is then blocked for good, and GenMC run with
--  -check-liveness reports that.
--
--  Why not simply spin until the word changes: that would let a
--  waiter go on as soon as the word is written, wake-up or no
--  wake-up, and a missing Wake would never be noticed.
--
--  The model is faithful in the direction that matters: it never
--  wakes a waiter that the kernel would leave asleep, except that
--  words which share a count wake together (the kernel may wake
--  early too, and callers must tolerate that).

with System.Storage_Elements;

with Gada.Async.Atomics; use Gada.Async.Atomics;

package body Gada.Async.Futex is

   --  Wake-ups received, counted. Nothing reads it; it is here for
   --  GenMC's sake. GenMC blocks a thread at the head of a loop when
   --  the iteration just finished wrote nothing new to shared memory,
   --  taking it for a loop that waits. A loop around Wait is not one
   --  of those: an iteration that slept and was woken has moved on,
   --  though it may have written nothing, or only the value already
   --  there (the lock's "exchange Contended for Contended"). The
   --  count makes that visible.
   --
   --  It must be written after the loop in Wait, not before. GenMC
   --  0.20.0 keeps one "current loop" per thread, the one entered
   --  last (ExecutionState::onLoopBegin, marked FIXME there), so only
   --  a write that follows the inner loop is credited to the
   --  iteration of the outer one. With the write before it, a worker
   --  that had been woken was reported as asleep for ever.
   Woken : aliased Unsigned_32 := 0;

   Buckets : constant := 16;
   type Count_Array is array (Unsigned_32 range 0 .. Buckets - 1)
     of aliased Unsigned_32;
   Wakes : Count_Array := (others => 0);

   function Bucket (Word : System.Address) return Unsigned_32;

   function Bucket (Word : System.Address) return Unsigned_32 is
      use System.Storage_Elements;
   begin
      return Unsigned_32 ((To_Integer (Word) / 4) mod Buckets);
   end Bucket;

   procedure Wait
     (Word       : System.Address;
      Expected   : Unsigned_32;
      Timeout_Ns : Integer_64)
   is
      pragma Unreferenced (Timeout_Ns);  --  time does not pass here
      B      : constant Unsigned_32 := Bucket (Word);
      Start  : constant Unsigned_32 := Load_4 (Wakes (B)'Address, Seq_Cst);
      Unused : Unsigned_32;
   begin
      --  A waker changes the word and then counts its wake-up. If the
      --  count was read after that, the word is seen changed here; if
      --  before, the loop below sees the count move.
      if Load_4 (Word, Seq_Cst) /= Expected then
         return;
      end if;
      loop
         exit when Load_4 (Wakes (B)'Address, Seq_Cst) /= Start;
      end loop;
      Unused := Fetch_Add_4 (Woken'Address, 1, Relaxed);
   end Wait;

   procedure Wake_One (Word : System.Address) is
      Unused : Unsigned_32;
   begin
      Unused := Fetch_Add_4 (Wakes (Bucket (Word))'Address, 1, Seq_Cst);
   end Wake_One;

   procedure Wake_All (Word : System.Address) is
   begin
      Wake_One (Word);
   end Wake_All;

end Gada.Async.Futex;
