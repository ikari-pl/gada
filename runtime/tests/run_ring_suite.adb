with AUnit.Assertions; use AUnit.Assertions;
with Interfaces;       use Interfaces;

with Gada.Async.Atomics;
with Gada.Async.Run_Ring;

package body Run_Ring_Suite is

   package Small is new Gada.Async.Run_Ring (Capacity => 8);
   use Small;

   --  The capacity the scheduler uses.
   package Full_Size is new Gada.Async.Run_Ring (Capacity => 256);

   procedure Test_First_In_First_Out
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      R : Ring;
   begin
      Reset (R);
      Assert (Is_Empty (R), "a reset ring is empty");
      Assert (Get (R) = No_Item, "Get on an empty ring gives No_Item");
      for V in Item range 1 .. 5 loop
         Assert (Put (R, V), "Put into a ring with room");
      end loop;
      Assert (not Is_Empty (R), "a ring with items is not empty");
      for V in Item range 1 .. 5 loop
         Assert (Get (R) = V, "items come out in the order put:" & V'Image);
      end loop;
      Assert (Get (R) = No_Item, "and then the ring is empty again");
   end Test_First_In_First_Out;

   procedure Test_Full_Ring_Refuses
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      R : Ring;
   begin
      Reset (R);
      for V in Item range 1 .. 8 loop
         Assert (Put (R, V), "the ring takes as many items as it has slots");
      end loop;
      Assert (not Put (R, 9), "a full ring refuses");
      Assert (Get (R) = 1, "the refused item displaced nothing");
      Assert (Put (R, 9), "one Get makes room for one Put");
      for V in Item range 2 .. 9 loop
         Assert (Get (R) = V, "order survives the refusal:" & V'Image);
      end loop;
   end Test_Full_Ring_Refuses;

   procedure Test_Indices_Wrap
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      R : Ring;
   begin
      Reset (R);
      --  Keep three queued while a hundred pass through eight slots.
      for V in Item range 1 .. 3 loop
         Assert (Put (R, V), "priming Put");
      end loop;
      for V in Item range 4 .. 100 loop
         Assert (Put (R, V), "Put past the end of the slot array");
         Assert (Get (R) = V - 3, "Get past the end of the slot array");
      end loop;
   end Test_Indices_Wrap;

   procedure Test_Grab_Takes_Half_Rounded_Up
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Victim, Thief : Ring;
   begin
      Reset (Victim);
      Reset (Thief);
      for V in Item range 1 .. 5 loop
         Assert (Put (Victim, V), "fill the victim");
      end loop;
      --  Half of five, rounded up, is the oldest three. The caller
      --  gets the newest of those; the other two are queued for it.
      Assert (Grab (Victim, Thief) = 3, "Grab returns the newest it took");
      Assert (Get (Thief) = 1, "the thief's ring holds the oldest");
      Assert (Get (Thief) = 2, "then the next");
      Assert (Get (Thief) = No_Item, "and no more");
      Assert (Get (Victim) = 4, "the victim keeps the newer half");
      Assert (Get (Victim) = 5, "in order");
      Assert (Get (Victim) = No_Item, "and nothing else");
   end Test_Grab_Takes_Half_Rounded_Up;

   procedure Test_Grab_Of_One_Leaves_Nothing_Queued
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Victim, Thief : Ring;
   begin
      Reset (Victim);
      Reset (Thief);
      Assert (Put (Victim, 7), "one item");
      Assert (Grab (Victim, Thief) = 7, "a lone item is taken");
      Assert (Is_Empty (Thief), "and goes to the caller, not the ring");
      Assert (Is_Empty (Victim), "the victim is empty");
   end Test_Grab_Of_One_Leaves_Nothing_Queued;

   procedure Test_Grab_From_Empty
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Victim, Thief : Ring;
   begin
      Reset (Victim);
      Reset (Thief);
      Assert (Grab (Victim, Thief) = No_Item, "nothing to take");
      Assert (Is_Empty (Thief), "and nothing appeared");
   end Test_Grab_From_Empty;

   procedure Test_Reset_Empties
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      R : Ring;
   begin
      Reset (R);
      for V in Item range 1 .. 4 loop
         Assert (Put (R, V), "fill");
      end loop;
      Reset (R);
      Assert (Is_Empty (R), "Reset drops what was queued");
      for V in Item range 1 .. 8 loop
         Assert (Put (R, V), "and all slots are free again");
      end loop;
   end Test_Reset_Empties;

   --  One owner puts Last items and now and then takes one back;
   --  Thieves tasks grab from it into rings of their own. Each item
   --  must be taken exactly once.
   Last    : constant := 200_000;
   Thieves : constant := 3;

   type Tally is array (Item range 1 .. Last) of aliased Unsigned_32;
   Taken : Tally;

   Victim    : Full_Size.Ring;
   Producing : aliased Unsigned_32;

   procedure Take (V : Item);

   procedure Take (V : Item) is
      Unused : Unsigned_32;
   begin
      Unused := Gada.Async.Atomics.Fetch_Add_4
        (Taken (V)'Address, 1, Gada.Async.Atomics.Seq_Cst);
   end Take;

   procedure Test_Every_Item_Taken_Once_Under_Theft
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      use Gada.Async.Atomics;

      task type Thief_Task;

      task body Thief_Task is
         Mine : Full_Size.Ring;
         V    : Item;
      begin
         Full_Size.Reset (Mine);
         loop
            V := Full_Size.Grab (Victim, Mine);
            if V = No_Item then
               exit when Load_4 (Producing'Address, Seq_Cst) = 0;
            else
               Take (V);
               loop
                  V := Full_Size.Get (Mine);
                  exit when V = No_Item;
                  Take (V);
               end loop;
            end if;
         end loop;
      end Thief_Task;

      V : Item;
   begin
      Taken := [others => 0];
      Full_Size.Reset (Victim);
      Store_4 (Producing'Address, 1, Seq_Cst);
      declare
         Pool : array (1 .. Thieves) of Thief_Task;
         pragma Unreferenced (Pool);
      begin
         for Next in Item range 1 .. Last loop
            if not Full_Size.Put (Victim, Next) then
               Take (Next);  --  full: the owner runs it itself
            end if;
            if Next mod 7 = 0 then
               V := Full_Size.Get (Victim);
               if V /= No_Item then
                  Take (V);
               end if;
            end if;
         end loop;
         loop
            V := Full_Size.Get (Victim);
            exit when V = No_Item;
            Take (V);
         end loop;
         Store_4 (Producing'Address, 0, Seq_Cst);
      end;
      for I in Taken'Range loop
         if Taken (I) /= 1 then
            Assert (False, "item" & I'Image & " was taken"
                           & Taken (I)'Image & " times");
         end if;
      end loop;
   end Test_Every_Item_Taken_Once_Under_Theft;

   overriding function Name
     (T : Run_Ring_Test) return AUnit.Message_String is
     (AUnit.Format ("Gada.Async.Run_Ring suite (PKG=async.run_ring)"));

   overriding procedure Register_Tests (T : in out Run_Ring_Test) is
      use AUnit.Test_Cases.Registration;
   begin
      Register_Routine
        (T, Test_First_In_First_Out'Access, "first in, first out");
      Register_Routine
        (T, Test_Full_Ring_Refuses'Access, "a full ring refuses a Put");
      Register_Routine
        (T, Test_Indices_Wrap'Access, "indices wrap round the slots");
      Register_Routine
        (T, Test_Grab_Takes_Half_Rounded_Up'Access,
         "Grab takes the older half, rounded up");
      Register_Routine
        (T, Test_Grab_Of_One_Leaves_Nothing_Queued'Access,
         "Grab of a lone item queues nothing");
      Register_Routine
        (T, Test_Grab_From_Empty'Access, "Grab from an empty ring");
      Register_Routine
        (T, Test_Reset_Empties'Access, "Reset empties the ring");
      Register_Routine
        (T, Test_Every_Item_Taken_Once_Under_Theft'Access,
         "every item is taken once with thieves at work");
   end Register_Tests;

end Run_Ring_Suite;
