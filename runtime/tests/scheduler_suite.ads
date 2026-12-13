--  AUnit suite for Gada.Async.Scheduler.
--
--  Sub-items 3a + 3b of Phase 3 ship the multi-worker scheduler:
--  Spawn / Yield / Init / Shutdown driving a pool of Worker Ada tasks
--  over a shared FIFO + per-worker yielded queues. This suite is the
--  smoke + invariant pass that gates 3a/3b and the scaffolding sub-
--  items (c)-(f) extend in place. Each test names the property it is
--  pinning so a regression points at the missing invariant, not at
--  "the scheduler is broken."

with AUnit;
with AUnit.Test_Cases;

package Scheduler_Suite is

   type Scheduler_Test is new AUnit.Test_Cases.Test_Case with null record;

   overriding procedure Register_Tests (T : in out Scheduler_Test);
   overriding function  Name (T : Scheduler_Test) return AUnit.Message_String;

   procedure Test_Init_Shutdown_Empty
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Shutdown_Without_Init_Is_Noop
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Single_Spawn_Runs_Body
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Multiple_Spawns_All_Run
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Yield_Re_Schedules
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Yield_From_Non_Goroutine_Is_Noop
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Init_Twice_Raises
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Spawn_Before_Init_Raises
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Pool_Distributes_Across_Workers
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Init_Default_Number_Of_CPUs
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Park_Unpark_Round_Trip
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Park_From_Non_Goroutine_Is_Noop
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Unpark_Of_No_Goroutine_Is_Noop
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Unpark_Before_Park_Is_Kept
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Unpark_In_The_Parking_Window
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Park_Unpark_Pairs_With_The_Window_Held_Open
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Woken_Goroutine_Moves_To_A_Free_Worker
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Goroutine_Behind_A_Busy_Worker_Is_Stolen
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_More_Goroutines_Than_A_Ring_Holds
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Ring_Is_Not_Starved_By_A_Pair_In_Run_Next
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Pinned_Goroutine_Yields_On_Its_Worker
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Global_Queue_Is_Not_Starved_By_A_Busy_Ring
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Pinned_Goroutine_Stays_On_Its_Worker
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Enter_Exit_Syscall_Round_Trip
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Syscall_Doesnt_Stall_Siblings
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Multi_Worker_Increments_Are_Exact
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Goroutine_Body_That_Raises_Is_Reaped_Cleanly
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Unhandled_Handler_Sees_Goroutine_Exception
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Goroutine_Panic_Exits_Through_Panic_Instance
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Closure_Roundtrip_Across_Goroutines
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Closure_Of_No_Goroutine_Is_Null
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Yield_Loop_Runs_Unparked_Goroutine
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Yield_Loop_Runs_Fresh_Spawn
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Panic_Isolation_Across_Goroutines
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Panic_Main_Fallback
     (T : in out AUnit.Test_Cases.Test_Case'Class);

   --  Collector roots for goroutines (roadmap/09, closures item,
   --  sub-item "Collector roots for goroutines").
   procedure Test_Parked_Goroutine_Stack_Is_Scanned
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Pending_Spawn_Payload_Is_Scanned
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Goroutine_Secondary_Stack_Is_Scanned
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Goroutines_Do_Not_Share_A_Secondary_Stack
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Spawn_From_Plain_Task_Under_Collection
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Worker_Allocation_Stress_Under_Collection
     (T : in out AUnit.Test_Cases.Test_Case'Class);

   procedure Test_Collections_During_Faults
     (T : in out AUnit.Test_Cases.Test_Case'Class);
   procedure Test_Collections_During_Switches
     (T : in out AUnit.Test_Cases.Test_Case'Class);

end Scheduler_Suite;
