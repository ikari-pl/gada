--  AUnit suite for Gada.Async.Run_Ring, the run queue of one
--  processor (ADR-0014, item 2).
--
--  The single-thread tests pin down what each operation returns. The
--  last test runs an owner against thieves and checks that every item
--  is taken exactly once; it is a smoke test only. What orderings the
--  ring needs is settled by the model checker (`make modelcheck`),
--  which this suite does not replace.

with AUnit;
with AUnit.Test_Cases;

package Run_Ring_Suite is

   type Run_Ring_Test is new AUnit.Test_Cases.Test_Case with null record;

   overriding procedure Register_Tests (T : in out Run_Ring_Test);
   overriding function  Name (T : Run_Ring_Test) return AUnit.Message_String;

   procedure Test_First_In_First_Out
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Full_Ring_Refuses
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Indices_Wrap
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Grab_Takes_Half_Rounded_Up
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Grab_Of_One_Leaves_Nothing_Queued
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Grab_From_Empty
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Reset_Empties
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Every_Item_Taken_Once_Under_Theft
     (T : in out AUnit.Test_Cases.Test_Case'Class);

end Run_Ring_Suite;
