--  Gada.Async.Idle
--
--  Which scheduler workers sleep, and who wakes them (ADR-0014, item
--  4). The rules are Go's (runtime/proc.go, "Worker thread parking
--  and unparking"):
--
--    * A worker with nothing to run becomes a searcher and tries to
--      steal, unless searchers already number half the busy workers.
--    * Whoever makes a goroutine runnable queues it first and then
--      calls Wake_One, which wakes one sleeping worker as a searcher
--      only when no worker is searching.
--    * A searcher that finds work stops searching and, if it was the
--      last one, calls Wake_One before it runs the work. So wake-ups
--      are chained, one worker at a time, and stop when there is no
--      more work than workers.
--    * A worker that finds nothing lists itself as idle, stops
--      searching, looks at every queue once more, and only then
--      sleeps. The second look is what makes the scheme safe: either
--      the thread that queued work sees the worker listed, or the
--      worker sees the work.
--
--  That last point needs a full barrier on both sides: the queueing
--  thread stores to a ring and then reads the counters here, the
--  worker stores to the counters and then reads the rings, and the
--  ring's own stores are weaker than sequentially consistent. Both
--  Wake_One and Prepare_Sleep therefore contain a fence. Removing
--  either loses a wake-up under weak memory, which `make modelcheck`
--  demonstrates.
--
--  This package holds the counters, the list of idle workers and
--  their sleep words. It knows nothing of goroutines or queues: the
--  scheduler supplies the looking. How a worker uses it:
--
--      Searching := False;
--      loop
--         look in my own queues; exit when found;
--         if Searching or else Try_Search (S) then
--            Searching := True;
--            try to steal; exit when found;
--         end if;
--         Prepare_Sleep (S, Me, Searching);
--         Searching := Sleep_Unless
--           (S, Me, Stay => any queue anywhere has work, Timeout);
--      end loop;
--      if Searching and then Found_Work (S) then
--         Wake_One (S);
--      end if;
--
--  Checked with GenMC (`make modelcheck`); see Gada.Async.Run_Ring
--  for what that asks of this code.

with Interfaces; use Interfaces;

with Gada.Async.Locks;

package Gada.Async.Idle with Preelaborate is

   Max_Workers : constant := 256;
   subtype Worker_Id is Unsigned_32 range 1 .. Max_Workers;

   type State is limited private;

   --  Every one of Workers workers awake, none searching. Not safe
   --  while any thread uses S.
   procedure Reset (S : in out State; Workers : Worker_Id);

   ----------------------------------------------------------------
   --  For a worker
   ----------------------------------------------------------------

   --  May the calling worker start searching? True counts it as a
   --  searcher.
   function Try_Search (S : in out State) return Boolean;

   --  The calling searcher found work and stops searching. True when
   --  it was the last searcher: the caller must then call Wake_One.
   function Found_Work (S : in out State) return Boolean;

   --  Lists W as idle and, when Searching, stops counting it as a
   --  searcher. The caller must now look at every queue again and
   --  call Cancel_Sleep or Sleep.
   procedure Prepare_Sleep
     (S : in out State; W : Worker_Id; Searching : Boolean);

   --  The second look found work. Takes W off the idle list; W is a
   --  searcher from here on (whether it took itself off or a waker
   --  already had).
   procedure Cancel_Sleep (S : in out State; W : Worker_Id);

   --  Sleeps until W is woken or Timeout_Ns nanoseconds have passed
   --  (Futex.Forever: no limit). True: woken, and counted as a
   --  searcher by whoever did it. False: not woken; W took itself off
   --  the idle list and is not a searcher.
   function Sleep
     (S : in out State; W : Worker_Id; Timeout_Ns : Integer_64)
      return Boolean;

   --  What follows Prepare_Sleep and the second look, as one call:
   --  Cancel_Sleep when Stay (the look found work), Sleep otherwise.
   --  True when the caller is a searcher afterwards.
   function Sleep_Unless
     (S          : in out State;
      W          : Worker_Id;
      Stay       : Boolean;
      Timeout_Ns : Integer_64) return Boolean;

   ----------------------------------------------------------------
   --  For whoever makes work
   ----------------------------------------------------------------

   --  Call after queueing work that any worker may take. Wakes one
   --  sleeping worker when none is searching.
   procedure Wake_One (S : in out State);

   --  Call after queueing work that only W may take. Wakes W if it
   --  sleeps.
   procedure Wake (S : in out State; W : Worker_Id);

   --  Wakes every sleeping worker (shutdown).
   procedure Wake_All (S : in out State);

   ----------------------------------------------------------------
   --  Snapshots, for tests and for deadlock detection
   ----------------------------------------------------------------

   function Idle_Count (S : in out State) return Unsigned_32;
   function Searching_Count (S : in out State) return Unsigned_32;

private

   Awake  : constant Unsigned_32 := 0;
   Asleep : constant Unsigned_32 := 1;

   None : constant Unsigned_32 := 0;

   --  Under Guard, a worker is on the idle list exactly when its Word
   --  is Asleep. Whoever takes it off sets Awake in the same critical
   --  section, so a worker that wakes for any reason can tell from
   --  the word alone whether it is still listed.
   type Slot is record
      Word : aliased Unsigned_32;
      Next : Unsigned_32;   --  idle-list links, under Guard
      Prev : Unsigned_32;
   end record;

   type Slot_Array is array (Worker_Id) of Slot;

   type State is limited record
      Workers     : Unsigned_32;
      N_Idle      : aliased Unsigned_32;  --  length of the idle list
      N_Searching : aliased Unsigned_32;
      Guard       : Locks.Lock;
      First       : Unsigned_32;          --  head of the idle list
      Slots       : Slot_Array;
   end record;

end Gada.Async.Idle;
