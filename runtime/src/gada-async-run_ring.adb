with Gada.Async.Atomics; use Gada.Async.Atomics;

package body Gada.Async.Run_Ring is

   procedure Reset (R : in out Ring) is
   begin
      Store_4 (R.Head'Address, 0, Seq_Cst);
      Store_4 (R.Tail'Address, 0, Seq_Cst);
      for I in R.Buf'Range loop
         Store_8 (R.Buf (I)'Address, No_Item, Seq_Cst);
      end loop;
   end Reset;

   function Put (R : in out Ring; V : Item) return Boolean is
      H : constant Unsigned_32 := Load_4 (R.Head'Address, Acquire);
      T : constant Unsigned_32 := Load_4 (R.Tail'Address, Relaxed);
   begin
      if T - H >= Capacity then
         return False;
      end if;
      --  The slot first, then the tail: a thief reads slots below the
      --  tail it loaded, and the Release store is what lets it see
      --  the slot's value.
      Store_8 (R.Buf (T and Mask)'Address, V, Relaxed);
      Store_4 (R.Tail'Address, T + 1, Release);  --  modelcheck: tail-store
      return True;
   end Put;

   --  Get and Grab retry when a compare-and-swap loses to another
   --  thread. Their loops are written so that every line also runs
   --  when nothing is lost: whether a run of the tests loses a race
   --  is a matter of timing, and line coverage must not depend on it.

   function Get (R : in out Ring) return Item is
      H    : aliased Unsigned_32;
      T    : Unsigned_32;
      V    : Item := No_Item;
      Done : Boolean := False;
   begin
      while not Done loop
         H := Load_4 (R.Head'Address, Acquire);
         T := Load_4 (R.Tail'Address, Relaxed);
         if T = H then
            V := No_Item;
            Done := True;
         else
            V := Load_8 (R.Buf (H and Mask)'Address, Relaxed);
            --  Fails when a thief moved the head; then look again.
            Done := Compare_Exchange_4
              (R.Head'Address, H'Address, H + 1, False, Release, Acquire);
         end if;
      end loop;
      return V;
   end Get;

   function Grab (From : in out Ring; Into : in out Ring) return Item is
      H    : aliased Unsigned_32;
      T    : Unsigned_32;
      N    : Unsigned_32;
      Mine : constant Unsigned_32 := Load_4 (Into.Tail'Address, Relaxed);
      V    : Item := No_Item;
      Done : Boolean := False;
   begin
      while not Done loop
         H := Load_4 (From.Head'Address, Acquire);
         T := Load_4 (From.Tail'Address, Acquire);  --  modelcheck: thief-tail
         N := T - H;
         N := N - N / 2;
         if N = 0 then
            V := No_Item;
            Done := True;
         elsif N <= Capacity / 2 then
            --  (More than half a ring means Head and Tail were read
            --  at different moments; they are read again.)
            for I in 0 .. N - 1 loop
               V := Load_8 (From.Buf ((H + I) and Mask)'Address, Relaxed);
               Store_8 (Into.Buf ((Mine + I) and Mask)'Address, V, Relaxed);
            end loop;
            --  If this succeeds the copies are ours, and V is the
            --  newest of them: it goes to the caller and the others
            --  are published.
            Done := Compare_Exchange_4
              (From.Head'Address, H'Address, H + N, False, Release, Acquire);
            if Done and then N > 1 then
               Store_4 (Into.Tail'Address, Mine + N - 1, Release);
            end if;
         end if;
      end loop;
      return V;
   end Grab;

   function Is_Empty (R : in out Ring) return Boolean is
      H : constant Unsigned_32 := Load_4 (R.Head'Address, Acquire);
      T : constant Unsigned_32 := Load_4 (R.Tail'Address, Acquire);
   begin
      return H = T;
   end Is_Empty;

end Gada.Async.Run_Ring;
