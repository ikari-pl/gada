with Interfaces;  use Interfaces;
with MC_Platform; use MC_Platform;
with Gada.Async.Atomics; use Gada.Async.Atomics;
with Gada.Async.Futex;
with Gada.Async.Idle;

package body Idle_Check is

   Workers : constant := 1;   --  see the spec before raising this

   S : Gada.Async.Idle.State;

   --  The queue: Put counts items queued, Taken items removed.
   Put   : aliased Unsigned_32 := 0;
   Taken : aliased Unsigned_32 := 0;

   Ids : array (Unsigned_32 range 1 .. Workers) of aliased Unsigned_32 :=
     (others => 0);

   function Has_Work return Boolean;

   function Has_Work return Boolean is
     (Load_4 (Taken'Address, Acquire) /= Load_4 (Put'Address, Acquire));

   function Take return Boolean;

   function Take return Boolean is
      H : aliased Unsigned_32;
   begin
      loop
         H := Load_4 (Taken'Address, Acquire);
         if H = Load_4 (Put'Address, Acquire) then
            return False;
         end if;
         if Compare_Exchange_4
           (Taken'Address, H'Address, H + 1, False, Release, Acquire)
         then
            return True;
         end if;
      end loop;
   end Take;

   --  Out of line on purpose: with the address of a global and a
   --  Release ordering both known at the call, GNAT-LLVM (3674c2c9)
   --  emits a call to __atomic_store_4 where it should emit a store,
   --  and GenMC cannot follow a call.
   procedure Publish (Cell : not null access Unsigned_32; V : Unsigned_32)
     with No_Inline;

   procedure Publish (Cell : not null access Unsigned_32; V : Unsigned_32) is
   begin
      Store_4 (Cell.all'Address, V, Release);
   end Publish;

   function Producer (Arg : Arg_Ptr) return Arg_Ptr with Convention => C;

   function Producer (Arg : Arg_Ptr) return Arg_Ptr is
   begin
      for I in Unsigned_32 range 1 .. Workers loop
         Publish (Put'Access, I);
         Gada.Async.Idle.Wake_One (S);
      end loop;
      return Arg;
   end Producer;

   function Worker (Arg : Arg_Ptr) return Arg_Ptr with Convention => C;

   function Worker (Arg : Arg_Ptr) return Arg_Ptr is
      use Gada.Async.Idle;
      Me        : constant Worker_Id := Arg.all;
      Searching : Boolean := False;
      Got       : Boolean := False;
   begin
      loop
         if Searching or else Try_Search (S) then
            Searching := True;
            Got := Take;
         end if;
         exit when Got;
         Prepare_Sleep (S, Me, Searching);
         if Has_Work then
            Cancel_Sleep (S, Me);
            Searching := True;
         else
            Searching := Sleep (S, Me, Gada.Async.Futex.Forever);
         end if;
      end loop;
      if Searching and then Found_Work (S) then
         Wake_One (S);
      end if;
      return Arg;
   end Worker;

   function Main return Interfaces.C.int is
      Producer_Id : Thread_Id;
      Worker_Ids  : array (Unsigned_32 range 1 .. Workers) of Thread_Id;
   begin
      Gada.Async.Idle.Reset (S, Workers);
      for W in Worker_Ids'Range loop
         Ids (W) := W;
         Worker_Ids (W) := Spawn (Worker'Access, Ids (W)'Access);
      end loop;
      Producer_Id := Spawn (Producer'Access, null);
      Join (Producer_Id);
      for W in Worker_Ids'Range loop
         Join (Worker_Ids (W));
      end loop;
      return 0;
   end Main;

end Idle_Check;
