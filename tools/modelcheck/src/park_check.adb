with Interfaces;  use Interfaces;
with MC_Platform; use MC_Platform;
with Gada.Async.Atomics; use Gada.Async.Atomics;
with Gada.Async.Park_Word;

package body Park_Check is

   Wakers : constant := 2;

   W : Gada.Async.Park_Word.Word;

   --  Stands for the goroutine's saved registers. A plain variable on
   --  purpose: whoever queues the goroutine reads it, and GenMC
   --  reports a race if that can happen while the worker still
   --  writes it.
   Context : Unsigned_32 := 0;

   Queued : aliased Unsigned_32 := 0;   --  times the goroutine was queued
   Parked : aliased Unsigned_32 := 0;   --  1 if Begin_Park said "switch"

   procedure Queue;

   procedure Queue is
      Unused : Unsigned_32;
   begin
      if Context /= 1 then
         Fail (100);   --  queued with its context not saved
      end if;
      Unused := Fetch_Add_4 (Queued'Address, 1, Seq_Cst);
   end Queue;

   function Goroutine_And_Worker (Arg : Arg_Ptr) return Arg_Ptr
     with Convention => C;

   function Goroutine_And_Worker (Arg : Arg_Ptr) return Arg_Ptr is
   begin
      if Gada.Async.Park_Word.Begin_Park (W) then
         Store_4 (Parked'Address, 1, Seq_Cst);
         Context := 1;                      --  the switch saves it
         if not Gada.Async.Park_Word.Commit_Park (W) then
            Queue;                          --  the worker's own job
         end if;
      end if;
      return Arg;
   end Goroutine_And_Worker;

   function Waker (Arg : Arg_Ptr) return Arg_Ptr with Convention => C;

   function Waker (Arg : Arg_Ptr) return Arg_Ptr is
   begin
      if Gada.Async.Park_Word.Unpark (W) then
         Queue;
      end if;
      return Arg;
   end Waker;

   function Main return Interfaces.C.int is
      G   : Thread_Id;
      Ids : array (1 .. Wakers) of Thread_Id;
   begin
      Gada.Async.Park_Word.Reset (W);
      G := Spawn (Goroutine_And_Worker'Access, null);
      for I in Ids'Range loop
         Ids (I) := Spawn (Waker'Access, null);
      end loop;
      Join (G);
      for I in Ids'Range loop
         Join (Ids (I));
      end loop;
      --  Both Unparks have happened, so a goroutine that parked has
      --  been woken: queued once, by somebody. One that did not park
      --  was never off the processor and must not be queued.
      if Load_4 (Queued'Address, Seq_Cst)
        /= Load_4 (Parked'Address, Seq_Cst)
      then
         Fail (300);
      end if;
      return 0;
   end Main;

end Park_Check;
