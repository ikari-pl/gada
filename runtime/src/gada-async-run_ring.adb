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

   function Get (R : in out Ring) return Item is
      H : aliased Unsigned_32;
      T : Unsigned_32;
      V : Item;
   begin
      loop
         H := Load_4 (R.Head'Address, Acquire);
         T := Load_4 (R.Tail'Address, Relaxed);
         if T = H then
            return No_Item;
         end if;
         V := Load_8 (R.Buf (H and Mask)'Address, Relaxed);
         if Compare_Exchange_4
           (R.Head'Address, H'Address, H + 1, False, Release, Acquire)
         then
            return V;
         end if;
         --  A thief moved the head; look again.
      end loop;
   end Get;

   function Grab (From : in out Ring; Into : in out Ring) return Item is
      H    : aliased Unsigned_32;
      T    : Unsigned_32;
      N    : Unsigned_32;
      Mine : constant Unsigned_32 := Load_4 (Into.Tail'Address, Relaxed);
      V    : Item;
   begin
      loop
         H := Load_4 (From.Head'Address, Acquire);
         T := Load_4 (From.Tail'Address, Acquire);  --  modelcheck: thief-tail
         N := T - H;
         N := N - N / 2;
         if N = 0 then
            return No_Item;
         end if;
         --  More than half a ring means Head and Tail were read at
         --  different moments; read them again.
         if N <= Capacity / 2 then
            for I in 0 .. N - 1 loop
               V := Load_8 (From.Buf ((H + I) and Mask)'Address, Relaxed);
               Store_8 (Into.Buf ((Mine + I) and Mask)'Address, V, Relaxed);
            end loop;
            if Compare_Exchange_4
              (From.Head'Address, H'Address, H + N, False, Release, Acquire)
            then
               --  The copies are ours. Hand the newest to the caller
               --  and publish the rest.
               N := N - 1;
               V := Load_8 (Into.Buf ((Mine + N) and Mask)'Address, Relaxed);
               if N > 0 then
                  Store_4 (Into.Tail'Address, Mine + N, Release);
               end if;
               return V;
            end if;
         end if;
      end loop;
   end Grab;

   function Is_Empty (R : in out Ring) return Boolean is
      H : constant Unsigned_32 := Load_4 (R.Head'Address, Acquire);
      T : constant Unsigned_32 := Load_4 (R.Tail'Address, Acquire);
   begin
      return H = T;
   end Is_Empty;

end Gada.Async.Run_Ring;
