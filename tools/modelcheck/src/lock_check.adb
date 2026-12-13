with Interfaces;  use Interfaces;
with MC_Platform; use MC_Platform;
with Gada.Async.Locks;

package body Lock_Check is

   Threads : constant := 3;

   L      : Gada.Async.Locks.Lock;
   Shared : Unsigned_32 := 0;   --  plain on purpose

   function Worker (Arg : Arg_Ptr) return Arg_Ptr with Convention => C;

   function Worker (Arg : Arg_Ptr) return Arg_Ptr is
   begin
      Gada.Async.Locks.Acquire (L);
      Shared := Shared + 1;
      Gada.Async.Locks.Release (L);
      return Arg;
   end Worker;

   function Main return Interfaces.C.int is
      Ids : array (1 .. Threads) of Thread_Id;
   begin
      Gada.Async.Locks.Reset (L);
      for I in Ids'Range loop
         Ids (I) := Spawn (Worker'Access, null);
      end loop;
      for I in Ids'Range loop
         Join (Ids (I));
      end loop;
      if Shared /= Threads then
         Fail (300);
      end if;
      return 0;
   end Main;

end Lock_Check;
