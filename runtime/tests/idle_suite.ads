--  AUnit suite for what a scheduler worker sleeps with (ADR-0014,
--  items 1 and 4): Gada.Async.Futex, Gada.Async.Locks,
--  Gada.Async.Park_Word and Gada.Async.Idle.
--
--  These tests pin down what each operation does, one thread at a
--  time where that is possible, and with a second task only where the
--  operation is about a second task. Whether the protocols hold up
--  under every interleaving and memory ordering is the model
--  checker's job (`make modelcheck`), not this suite's.

with AUnit;
with AUnit.Test_Cases;

package Idle_Suite is

   type Idle_Test is new AUnit.Test_Cases.Test_Case with null record;

   overriding procedure Register_Tests (T : in out Idle_Test);
   overriding function  Name (T : Idle_Test) return AUnit.Message_String;

   --  Futex
   procedure Test_Wait_Returns_When_Word_Differs
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Wait_Times_Out
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Wake_Ends_A_Wait
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Portable_Futex
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Deadline_Arithmetic
     (T : in out AUnit.Test_Cases.Test_Case'Class);

   --  Locks
   procedure Test_Lock_Excludes
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Lock_Waiter_Is_Woken
     (T : in out AUnit.Test_Cases.Test_Case'Class);

   --  Park word
   procedure Test_Park_Then_Unpark
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Unpark_Before_Park
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Unpark_During_The_Switch
     (T : in out AUnit.Test_Cases.Test_Case'Class);

   --  Idle protocol
   procedure Test_Searcher_Limit
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Last_Searcher_Is_Told
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Prepare_And_Cancel
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Wake_One_Claims_A_Sleeper
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Wake_One_Leaves_Sleepers_When_Somebody_Searches
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Sleep_Times_Out
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Wake_Of_One_Worker
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Wake_All
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Sleeping_Worker_Is_Woken
     (T : in out AUnit.Test_Cases.Test_Case'Class);

end Idle_Suite;
