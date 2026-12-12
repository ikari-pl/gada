with Interfaces;   use Interfaces;
with Ring;         use Ring;
with Ring_Types;   use Ring_Types;
with Ring_Config;

package body Harness is


   Items   : constant := Ring_Config.Items;
   Thieves : constant := Ring_Config.Thieves;

   --  Shared state -----------------------------------------------------------

   Q : Ring_T := (Head => 0, Tail => 0, Buf => (others => 0));

   --  Taken (W, I) = how many times worker W took item I. Row 0 is the owner
   --  (and main's final drain), rows 1 .. Thieves the thieves. Each row is
   --  written by one thread only and read by main after pthread_join.
   type Tally_T is array (Unsigned_32 range 0 .. Thieves,
                          Unsigned_32 range 1 .. Items) of Unsigned_32;
   Taken : Tally_T := (others => (others => 0));

   --  Thread arguments: each thief gets a pointer to its own worker number
   --  (written by main before the threads start).
   Ids : array (Unsigned_32 range 1 .. Thieves) of aliased Unsigned_32 :=
     (others => 0);

   procedure Take (Worker : Unsigned_32; V : Unsigned_32) is
   begin
      if V < 1 or else V > Items then
         Fail (100);   --  garbage / stale slot value
      end if;
      Taken (Worker, V) := Taken (Worker, V) + 1;
   end Take;

   --  Threads ----------------------------------------------------------------

   function Owner (Arg : Arg_Ptr) return Arg_Ptr is
      V : Unsigned_32;
   begin
      for I in Unsigned_32 range 1 .. Items loop
         if not Put (Q, I) then
            Take (0, I);   --  ring full: the owner runs the item itself
         end if;
      end loop;
      V := Get (Q);
      if V /= 0 then
         Take (0, V);
      end if;
      return Arg;
   end Owner;

   function Thief (Arg : Arg_Ptr) return Arg_Ptr is
      Id    : constant Unsigned_32 := Arg.all;
      Batch : aliased Batch_T;
      N     : Unsigned_32;
   begin
      N := Grab (Q, Batch'Access);
      if N > 0 then
         for I in 0 .. N - 1 loop
            Take (Id, Batch (I));
         end loop;
      end if;
      return Arg;
   end Thief;

   function Main return Interfaces.C.int is
      Owner_Id  : Thread_Id;
      Thief_Ids : array (Unsigned_32 range 1 .. Thieves) of Thread_Id;
      V         : Unsigned_32;
      Sum       : Unsigned_32;
   begin
      Owner_Id := Spawn (Owner'Access, null);
      for W in Thief_Ids'Range loop
         Ids (W) := W;
         Thief_Ids (W) := Spawn (Thief'Access, Ids (W)'Access);
      end loop;

      Join (Owner_Id);
      for W in Thief_Ids'Range loop
         Join (Thief_Ids (W));
      end loop;

      --  Drain what is left (single-threaded now).
      loop
         V := Get (Q);
         exit when V = 0;
         Take (0, V);
      end loop;

      for I in Unsigned_32 range 1 .. Items loop
         Sum := 0;
         for W in Unsigned_32 range 0 .. Thieves loop
            Sum := Sum + Taken (W, I);
         end loop;
         if Sum /= 1 then
            Fail (300);   --  item lost or taken twice
         end if;
      end loop;
      return 0;
   end Main;

end Harness;
