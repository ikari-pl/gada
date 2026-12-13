with Interfaces;  use Interfaces;
with MC_Platform; use MC_Platform;
with Gada.Async.Run_Ring;

package body Ring_Check is

   Capacity : constant := 4;
   Items    : constant := 5;   --  one more than fits: Put must refuse once
   Thieves  : constant := 2;

   package Rings is new Gada.Async.Run_Ring (Capacity);
   use Rings;

   Victim : Ring;
   Stolen : array (Unsigned_32 range 1 .. Thieves) of Ring;

   --  Taken (W, I): how often worker W took item I. Row 0 is the
   --  owner and main's final sweep. One thread writes each row; main
   --  reads them all after the joins.
   type Tally is array (Unsigned_32 range 0 .. Thieves,
                        Item range 1 .. Items) of Unsigned_32;
   Taken : Tally := (others => (others => 0));

   Ids : array (Unsigned_32 range 1 .. Thieves) of aliased Unsigned_32 :=
     (others => 0);

   procedure Take (Worker : Unsigned_32; V : Item);

   procedure Take (Worker : Unsigned_32; V : Item) is
   begin
      if V < 1 or else V > Items then
         Fail (100);   --  not an item: a slot was read before its write
      end if;
      Taken (Worker, V) := Taken (Worker, V) + 1;
   end Take;

   function Owner (Arg : Arg_Ptr) return Arg_Ptr with Convention => C;

   function Owner (Arg : Arg_Ptr) return Arg_Ptr is
      V : Item;
   begin
      for I in Item range 1 .. Items loop
         if not Put (Victim, I) then
            Take (0, I);   --  full: the owner runs the item itself
         end if;
      end loop;
      V := Get (Victim);
      if V /= No_Item then
         Take (0, V);
      end if;
      return Arg;
   end Owner;

   function Thief (Arg : Arg_Ptr) return Arg_Ptr with Convention => C;

   function Thief (Arg : Arg_Ptr) return Arg_Ptr is
      Id : constant Unsigned_32 := Arg.all;
      V  : Item;
   begin
      V := Grab (Victim, Stolen (Id));
      while V /= No_Item loop
         Take (Id, V);
         V := Get (Stolen (Id));
      end loop;
      return Arg;
   end Thief;

   function Main return Interfaces.C.int is
      Owner_Id  : Thread_Id;
      Thief_Ids : array (Unsigned_32 range 1 .. Thieves) of Thread_Id;
      V         : Item;
      Sum       : Unsigned_32;
   begin
      Reset (Victim);
      for W in Stolen'Range loop
         Reset (Stolen (W));
         Ids (W) := W;
      end loop;

      Owner_Id := Spawn (Owner'Access, null);
      for W in Thief_Ids'Range loop
         Thief_Ids (W) := Spawn (Thief'Access, Ids (W)'Access);
      end loop;
      Join (Owner_Id);
      for W in Thief_Ids'Range loop
         Join (Thief_Ids (W));
      end loop;

      loop
         V := Get (Victim);
         exit when V = No_Item;
         Take (0, V);
      end loop;

      for I in Item range 1 .. Items loop
         Sum := 0;
         for W in Unsigned_32 range 0 .. Thieves loop
            Sum := Sum + Taken (W, I);
         end loop;
         if Sum /= 1 then
            Fail (300);   --  an item was lost, or taken twice
         end if;
      end loop;
      return 0;
   end Main;

end Ring_Check;
