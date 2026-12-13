--  Gada.Async.Park_Word
--
--  The word that orders a goroutine's Park against the Unpark that
--  wakes it (ADR-0014, item 1). A goroutine is not bound to a worker,
--  so once it is runnable any worker may switch into it. That must
--  not happen while the worker it is leaving is still saving its
--  registers. The word has four values:
--
--    Empty     running or runnable, no wake-up owed
--    Parking   Park has decided to wait; the switch to the worker is
--              not finished
--    Parked    the worker is back on its own stack: the goroutine is
--              off every queue and its context is complete
--    Notified  an Unpark arrived before the park was complete
--
--  and three operations, one per party:
--
--    Begin_Park   the goroutine, before it switches to its worker
--    Commit_Park  the worker, after that switch has returned
--    Unpark       whoever wakes the goroutine
--
--  A goroutine is queued only by the party to whom one of these
--  functions says so, and never before its context is whole. One
--  Unpark makes one Park return; an Unpark that comes first is kept,
--  not lost; a second one before the next Park is absorbed.
--
--  Checked with GenMC (`make modelcheck`); see Gada.Async.Run_Ring
--  for what that asks of this code.

with Interfaces; use Interfaces;

package Gada.Async.Park_Word with Preelaborate is

   type Word is limited private;

   --  Sets Empty. Not safe while any other thread uses the word.
   procedure Reset (W : in out Word);

   --  Goroutine side. True: the word is now Parking and the caller
   --  must switch to its worker. False: a wake-up was already owed;
   --  it is consumed and the caller goes on running.
   function Begin_Park (W : in out Word) return Boolean;

   --  Worker side, once it runs on its own stack again. True: the
   --  goroutine is parked and may be resumed by another thread from
   --  this moment; the worker must not touch it again. False: an
   --  Unpark came during the switch; the word is Empty and the worker
   --  must queue the goroutine itself.
   function Commit_Park (W : in out Word) return Boolean;

   --  Waker side. True: the goroutine was parked and is now the
   --  caller's to queue. False: it was not parked (yet); the wake-up
   --  is recorded, or one was recorded already, and there is nothing
   --  to queue.
   function Unpark (W : in out Word) return Boolean;

private

   Empty    : constant Unsigned_32 := 0;
   Parking  : constant Unsigned_32 := 1;
   Parked   : constant Unsigned_32 := 2;
   Notified : constant Unsigned_32 := 3;

   type Word is limited record
      State : aliased Unsigned_32;
   end record;

end Gada.Async.Park_Word;
