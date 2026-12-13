with Gada.Async.Atomics; use Gada.Async.Atomics;
with Gada.Async.Futex;

package body Gada.Async.Idle is

   procedure Reset (S : in out State; Workers : Worker_Id) is
   begin
      S.Workers := Workers;
      Store_4 (S.N_Idle'Address, 0, Seq_Cst);
      Store_4 (S.N_Searching'Address, 0, Seq_Cst);
      Locks.Reset (S.Guard);
      S.First := None;
      for W in 1 .. Workers loop
         Store_4 (S.Slots (W).Word'Address, Awake, Seq_Cst);
         S.Slots (W).Next := None;
         S.Slots (W).Prev := None;
      end loop;
   end Reset;

   --  Both under Guard.

   procedure List (S : in out State; W : Worker_Id);

   procedure List (S : in out State; W : Worker_Id) is
      Unused : Unsigned_32;
   begin
      S.Slots (W).Prev := None;
      S.Slots (W).Next := S.First;
      if S.First /= None then
         S.Slots (S.First).Prev := W;
      end if;
      S.First := W;
      Store_4 (S.Slots (W).Word'Address, Asleep, Seq_Cst);
      Unused := Fetch_Add_4 (S.N_Idle'Address, 1, Seq_Cst);
   end List;

   procedure Unlist (S : in out State; W : Worker_Id);

   procedure Unlist (S : in out State; W : Worker_Id) is
      Before : constant Unsigned_32 := S.Slots (W).Prev;
      After  : constant Unsigned_32 := S.Slots (W).Next;
      Unused : Unsigned_32;
   begin
      if Before = None then
         S.First := After;
      else
         S.Slots (Before).Next := After;
      end if;
      if After /= None then
         S.Slots (After).Prev := Before;
      end if;
      S.Slots (W).Next := None;
      S.Slots (W).Prev := None;
      Store_4 (S.Slots (W).Word'Address, Awake, Seq_Cst);
      Unused := Fetch_Sub_4 (S.N_Idle'Address, 1, Seq_Cst);
   end Unlist;

   function Try_Search (S : in out State) return Boolean is
      Searching : constant Unsigned_32 :=
        Load_4 (S.N_Searching'Address, Seq_Cst);
      Idle      : constant Unsigned_32 := Load_4 (S.N_Idle'Address, Seq_Cst);
      Unused    : Unsigned_32;
   begin
      --  Searchers burn processor time; more of them than half the
      --  busy workers find nothing the others would not.
      if 2 * Searching >= S.Workers - Idle then
         return False;
      end if;
      Unused := Fetch_Add_4 (S.N_Searching'Address, 1, Seq_Cst);
      return True;
   end Try_Search;

   function Found_Work (S : in out State) return Boolean is
   begin
      return Fetch_Sub_4 (S.N_Searching'Address, 1, Seq_Cst) = 1;
   end Found_Work;

   procedure Prepare_Sleep
     (S : in out State; W : Worker_Id; Searching : Boolean)
   is
      Unused : Unsigned_32;
   begin
      Locks.Acquire (S.Guard);
      List (S, W);
      Locks.Release (S.Guard);
      if Searching then
         Unused := Fetch_Sub_4 (S.N_Searching'Address, 1, Seq_Cst);
      end if;
      --  The caller's second look at the queues must come after any
      --  Wake_One that did not see the two changes above.
      Fence (Seq_Cst);  --  modelcheck: sleeper-fence
   end Prepare_Sleep;

   procedure Cancel_Sleep (S : in out State; W : Worker_Id) is
      Unused : Unsigned_32;
   begin
      Locks.Acquire (S.Guard);
      if Load_4 (S.Slots (W).Word'Address, Seq_Cst) = Asleep then
         Unlist (S, W);
         Unused := Fetch_Add_4 (S.N_Searching'Address, 1, Seq_Cst);
      end if;
      --  Otherwise a waker took W off the list and counted it.
      Locks.Release (S.Guard);
   end Cancel_Sleep;

   function Sleep
     (S : in out State; W : Worker_Id; Timeout_Ns : Integer_64)
      return Boolean
   is
      Listed : Boolean;
   begin
      loop
         if Load_4 (S.Slots (W).Word'Address, Seq_Cst) /= Asleep then
            return True;
         end if;
         Futex.Wait (S.Slots (W).Word'Address, Asleep, Timeout_Ns);
         if Timeout_Ns /= Futex.Forever then
            --  Time may be up. Whether a waker got here first is
            --  settled under the lock.
            Locks.Acquire (S.Guard);
            Listed := Load_4 (S.Slots (W).Word'Address, Seq_Cst) = Asleep;
            if Listed then
               Unlist (S, W);
            end if;
            Locks.Release (S.Guard);
            return not Listed;
         end if;
      end loop;
   end Sleep;

   function Sleep_Unless
     (S          : in out State;
      W          : Worker_Id;
      Stay       : Boolean;
      Timeout_Ns : Integer_64) return Boolean is
   begin
      if Stay then
         Cancel_Sleep (S, W);
         return True;
      end if;
      return Sleep (S, W, Timeout_Ns);
   end Sleep_Unless;

   procedure Wake_One (S : in out State) is
      Zero  : aliased Unsigned_32 := 0;
      W     : Unsigned_32;
      Claim : Boolean;
   begin
      --  The loads below must come after any Prepare_Sleep whose
      --  second look did not see the work the caller just queued.
      Fence (Seq_Cst);  --  modelcheck: waker-fence
      if Load_4 (S.N_Idle'Address, Seq_Cst) = 0 then
         return;
      end if;
      --  One searcher is enough: it wakes the next if it finds work.
      if Load_4 (S.N_Searching'Address, Seq_Cst) /= 0 then
         return;
      end if;
      --  Claim a sleeper and count it as the searcher in one critical
      --  section, so that there is nothing to undo when another
      --  thread got there first or the sleeper woke by itself.
      Locks.Acquire (S.Guard);
      W := S.First;
      Claim := W /= None
        and then Compare_Exchange_4
          (S.N_Searching'Address, Zero'Address, 1, False, Seq_Cst, Seq_Cst);
      if Claim then
         Unlist (S, W);
      end if;
      Locks.Release (S.Guard);
      if Claim then
         Futex.Wake_One (S.Slots (W).Word'Address);
      end if;
   end Wake_One;

   procedure Wake (S : in out State; W : Worker_Id) is
      Hit    : Boolean;
      Unused : Unsigned_32;
   begin
      Fence (Seq_Cst);
      if Load_4 (S.Slots (W).Word'Address, Seq_Cst) /= Asleep then
         return;
      end if;
      Locks.Acquire (S.Guard);
      Hit := Load_4 (S.Slots (W).Word'Address, Seq_Cst) = Asleep;
      if Hit then
         Unlist (S, W);
         Unused := Fetch_Add_4 (S.N_Searching'Address, 1, Seq_Cst);
      end if;
      Locks.Release (S.Guard);
      if Hit then
         Futex.Wake_One (S.Slots (W).Word'Address);
      end if;
   end Wake;

   procedure Wake_All (S : in out State) is
      Unused : Unsigned_32;
   begin
      Locks.Acquire (S.Guard);
      while S.First /= None loop
         Unlist (S, S.First);
         Unused := Fetch_Add_4 (S.N_Searching'Address, 1, Seq_Cst);
      end loop;
      Locks.Release (S.Guard);
      for W in 1 .. S.Workers loop
         Futex.Wake_One (S.Slots (W).Word'Address);
      end loop;
   end Wake_All;

   function Idle_Count (S : in out State) return Unsigned_32 is
     (Load_4 (S.N_Idle'Address, Seq_Cst));

   function Searching_Count (S : in out State) return Unsigned_32 is
     (Load_4 (S.N_Searching'Address, Seq_Cst));

end Gada.Async.Idle;
