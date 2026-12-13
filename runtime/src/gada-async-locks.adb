with Gada.Async.Atomics; use Gada.Async.Atomics;
with Gada.Async.Futex;

package body Gada.Async.Locks is

   procedure Reset (L : in out Lock) is
   begin
      Store_4 (L.Word'Address, Free, Seq_Cst);
   end Reset;

   procedure Acquire (L : in out Lock) is
      Seen : aliased Unsigned_32 := Free;
   begin
      if Compare_Exchange_4
        (L.Word'Address, Seen'Address, Held, False,
         Atomics.Acquire, Atomics.Acquire)
      then
         return;
      end if;
      --  Somebody holds it. From here on, take it only as Contended:
      --  a thread that slept cannot know whether others still do, and
      --  Release wakes a sleeper only when it finds Contended.
      if Seen /= Contended then
         Seen := Exchange_4 (L.Word'Address, Contended, Atomics.Acquire);
      end if;
      while Seen /= Free loop
         Futex.Wait (L.Word'Address, Contended, Futex.Forever);
         Seen := Exchange_4 (L.Word'Address, Contended, Atomics.Acquire);
      end loop;
   end Acquire;

   procedure Release (L : in out Lock) is
   begin
      if Exchange_4 (L.Word'Address, Free, Atomics.Release) = Contended then
         Futex.Wake_One (L.Word'Address);  --  modelcheck: lock-wake
      end if;
   end Release;

end Gada.Async.Locks;
