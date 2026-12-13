with Gada.Async.Atomics; use Gada.Async.Atomics;

package body Gada.Async.Park_Word is

   procedure Reset (W : in out Word) is
   begin
      Store_4 (W.State'Address, Empty, Seq_Cst);
   end Reset;

   function Begin_Park (W : in out Word) return Boolean is
      Seen : aliased Unsigned_32 := Empty;
   begin
      if Compare_Exchange_4
        (W.State'Address, Seen'Address, Parking, False, Seq_Cst, Seq_Cst)
      then
         return True;
      end if;
      --  Notified. Only this goroutine moves the word out of that
      --  state, so a plain store is enough.
      Store_4 (W.State'Address, Empty, Seq_Cst);
      return False;
   end Begin_Park;

   function Commit_Park (W : in out Word) return Boolean is
      Seen : aliased Unsigned_32 := Parking;
   begin
      if Compare_Exchange_4  --  modelcheck: commit-cas
        (W.State'Address, Seen'Address, Parked, False, Seq_Cst, Seq_Cst)
      then
         return True;
      end if;
      --  Notified, and until the caller queues the goroutine nobody
      --  else will write the word.
      Store_4 (W.State'Address, Empty, Seq_Cst);
      return False;
   end Commit_Park;

   function Unpark (W : in out Word) return Boolean is
      Seen : aliased Unsigned_32 := Load_4 (W.State'Address, Seq_Cst);
   begin
      loop
         if Seen = Parked then
            if Compare_Exchange_4
              (W.State'Address, Seen'Address, Empty, False, Seq_Cst, Seq_Cst)
            then
               return True;
            end if;
         elsif Seen = Notified then
            return False;
         elsif Compare_Exchange_4
           (W.State'Address, Seen'Address, Notified, False, Seq_Cst, Seq_Cst)
         then
            --  It was Empty or Parking: leave the wake-up for
            --  Begin_Park or Commit_Park to find.
            return False;
         end if;
         --  A compare-and-swap lost a race and left the new value in
         --  Seen; decide again.
      end loop;
   end Unpark;

end Gada.Async.Park_Word;
