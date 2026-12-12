--  Body of Context_Suite — see spec for property list.
--
--  Suppress GNAT 15's `-gnatw_a` warning on AUnit's `new …_Test`
--  registration pattern (file-scope), same trade-off as
--  `tests/test_runner.adb` and `stress_gc_suite.adb`.
pragma Warnings (Off, "use of an anonymous access type allocator");

with AUnit.Assertions; use AUnit.Assertions;

with Ada.Exceptions;
with Ada.Real_Time;
with Ada.Synchronous_Task_Control;
with Ada.Text_IO;

with Gada.Async.Context; use Gada.Async.Context;
with Gada.Async.Thread_Local;
with Gada.Core.Memory;
with Gada.Core.Memory.Observers;
with System;
with System.Storage_Elements;
with Gc_Root_Helpers; use Gc_Root_Helpers;

package body Context_Suite is

   --  Package-level globals shared between the test driver and the
   --  trampolined Ping/Pong procedures. Each test resets them before
   --  use; the order of registered routines does not matter because
   --  each routine zeroes the counter and creates fresh contexts.
   --
   --  Globals (rather than test-procedure locals) because libco's
   --  entry signature is parameterless: there is no way to pass a
   --  closure pointer to the cothread, so the routines must reach
   --  through file-scope state. The Phase 3 scheduler (item 3) will
   --  hide this via the goroutine struct; here we deliberately keep
   --  the test plumbing thin so a regression points at the failing
   --  property, not a layer of indirection.
   Iter_Count : Natural := 0;
   Target_Iter : Natural := 0;

   Main_Ctx : Context := Null_Context;
   Ping_Ctx : Context := Null_Context;
   Pong_Ctx : Context := Null_Context;

   procedure Ping;
   procedure Pong;
   procedure Two_Context_Hello;
   procedure Quiet_Entry;
   Two_Context_Ran : Boolean := False;
   Quiet_Entry_Ran : Boolean := False;

   --  Quiet_Entry is the canary for the trampoline tail-stub: it sets
   --  a flag and *returns* (no Switch_To). Under the previous "fall
   --  off into libco UB" design this either crashed or hung; under
   --  the current No_Return Trampoline + Exits-table design control
   --  bounces back to the test driver via the recorded exit context.
   procedure Quiet_Entry is
   begin
      Quiet_Entry_Ran := True;
   end Quiet_Entry;

   procedure Probe_Register_With_Libgc;
   pragma Import
     (C, Probe_Register_With_Libgc, "gada_probe_register_with_libgc");

   --  Contexts of the switching tasks below (one task at a time).
   Task_Home : Context := Null_Context;
   Task_Refs : Ref_Array;

   --  Runs on a coroutine of the task: collects there, so the task's own
   --  stack is parked meanwhile, and comes back.
   procedure Collect_And_Return;
   procedure Collect_And_Return is
   begin
      Gada.Core.Memory.Collect;
      Switch_To (Task_Home);
   end Collect_And_Return;

   procedure Just_Return;
   procedure Just_Return is
   begin
      Switch_To (Task_Home);
   end Just_Return;

   task type Switcher (Foreign : Boolean) is
      entry Done (Intact : out Natural);
   end Switcher;

   task body Switcher is
      C     : Context;
      Cells : Addr_Array;
      Good  : Natural := 0;
   begin
      Task_Home := Active;
      if Foreign then
         Probe_Register_With_Libgc;
         Fill (Cells, Task_Refs);
         Make (C, Collect_And_Return'Access);
         Switch_To (C);
         Good := Intact_Count (Cells);
         Free (C);
         Gada.Core.Memory.Unregister_Thread;
      else
         Make (C, Just_Return'Access);
         --  Twice: the second switch takes the cached answer.
         Switch_To (C);
         Good := 1;
         Free (C);
         Make (C, Just_Return'Access);
         Switch_To (C);
         Good := 2;
         Free (C);
      end if;
      accept Done (Intact : out Natural) do
         Intact := Good;
      end Done;
   exception
      when others =>
         accept Done (Intact : out Natural) do
            Intact := 0;
         end Done;
   end Switcher;

   procedure Test_Switch_On_Unregistered_Thread
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      S : Switcher (Foreign => False);
      N : Natural;
   begin
      S.Done (N);
      Assert (N = 2, "switches completed:" & N'Image);
   end Test_Switch_On_Unregistered_Thread;

   procedure Test_Switch_Attaches_Foreign_Registered_Thread
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      N : Natural;
   begin
      Gada.Core.Memory.Initialize;
      declare
         S : Switcher (Foreign => True);
      begin
         S.Done (N);
      end;
      Assert (N = N_Cells, "cells kept on the parked thread stack:" & N'Image);
      Assert (Collected_Count (Task_Refs) = 0, "a held cell was collected");
   end Test_Switch_Attaches_Foreign_Registered_Thread;

   procedure Ping is
   begin
      while Iter_Count < Target_Iter loop
         Iter_Count := @ + 1;
         Switch_To (Pong_Ctx);
      end loop;
      --  Done — yield back to the test driver. After this Switch_To
      --  the cothread's stack frame is suspended at this exact PC;
      --  Free in the test driver releases the stack cleanly because
      --  the cothread is no longer Active by the time Free runs.
      Switch_To (Main_Ctx);
   end Ping;

   procedure Pong is
   begin
      loop
         Switch_To (Ping_Ctx);
         --  Pong runs forever from its own perspective. Control
         --  reaches here only when Ping yields to it; Ping yields
         --  back to Main_Ctx after Target_Iter rounds, so Pong's
         --  stack frame is suspended at this Switch_To when the
         --  test ends. Free reclaims it.
      end loop;
   end Pong;

   procedure Two_Context_Hello is
   begin
      Two_Context_Ran := True;
      Switch_To (Main_Ctx);
   end Two_Context_Hello;

   --  ## Collector roots
   --
   --  Hold_Cells keeps N_Cells cells only on its own (context) stack and
   --  switches back to the driver, which collects while the context is
   --  parked; when resumed it reports how many cells are intact.
   --  Collect_Here collects while it is the running context, with cells
   --  on its own stack and on the driver's (parked) thread stack.
   Hold_Refs     : Ref_Array;
   Hold_Intact   : Natural := 0;
   Here_Refs     : Ref_Array;
   Here_Kept     : Natural := 0;
   Here_Intact   : Natural := 0;

   procedure Hold_Cells;
   procedure Hold_Cells is
      Cells : Addr_Array;
   begin
      Fill (Cells, Hold_Refs);
      Switch_To (Main_Ctx);
      Hold_Intact := Intact_Count (Cells);
   end Hold_Cells;

   --  Register_Holder parks with N_Held cells' addresses only in callee-
   --  saved registers (see gc_register_probe.c). The addresses are kept
   --  disguised everywhere else.
   N_Held : constant := 9;
   type Word is mod 2 ** Standard'Address_Size;
   type Word_Array is array (1 .. N_Held) of Word with Convention => C;
   Register_Refs   : array (1 .. N_Held) of Gada.Core.Memory.Observers.Weak_Ref;
   Register_Hidden : Word_Array := [others => 0];

   procedure Hold_In_Registers
     (Hidden : in out Word_Array; Fn : Entry_Procedure)
     with Import, Convention => C,
          External_Name => "gada_probe_hold_in_registers";

   procedure Allocate_Hidden (I : Positive);
   procedure Allocate_Hidden (I : Positive) is
      A : constant System.Address := Gada.Core.Memory.Allocate (16);
   begin
      Register_Refs (I) := Gada.Core.Memory.Observers.Watch (A);
      Register_Hidden (I) :=
        not Word (System.Storage_Elements.To_Integer (A));
   end Allocate_Hidden;

   procedure Back_To_Main;
   procedure Back_To_Main is
   begin
      Switch_To (Main_Ctx);
   end Back_To_Main;

   procedure Register_Holder;
   procedure Register_Holder is
   begin
      Hold_In_Registers (Register_Hidden, Back_To_Main'Access);
   end Register_Holder;

   procedure Collect_Here;
   procedure Collect_Here is
      Cells : Addr_Array;
   begin
      Fill (Cells, Here_Refs);
      Gada.Core.Memory.Collect;
      Here_Kept := N_Cells - Collected_Count (Here_Refs);
      Here_Intact := Intact_Count (Cells);
   end Collect_Here;

   overriding function Name
     (T : Context_Test) return AUnit.Message_String is
     (AUnit.Format ("Gada.Async.Context suite (PKG=async.context)"));

   overriding procedure Register_Tests (T : in out Context_Test) is
      use AUnit.Test_Cases.Registration;
   begin
      Register_Routine
        (T, Test_Make_Free_Round_Trip'Access,
         "Make/Free is balanced — 1000 cycles complete without "
         & "raising and yield non-null contexts");
      Register_Routine
        (T, Test_Two_Context_Switch'Access,
         "Switch_To dispatches into the trampoline'd entry "
         & "procedure and returns to the caller");
      Register_Routine
        (T, Test_Ping_Pong_1M_Iterations'Access,
         "1M ping-pong iterations complete in < 1 s wall-clock");
      Register_Routine
        (T, Test_Free_Null_Context'Access,
         "Free (Null_Context) is a no-op and leaves the handle "
         & "as Null_Context (idempotent half-init / half-teardown)");
      Register_Routine
        (T, Test_Parked_Context_Stack_Is_Scanned'Access,
         "cells only on a parked context's stack survive a collection");
      Register_Routine
        (T, Test_Collect_On_A_Context_Scans_Both_Stacks'Access,
         "a collection run on a context scans it and the parked thread"
         & " stack");
      Register_Routine
        (T, Test_Register_Only_Pointers_Are_Scanned'Access,
         "pointers a parked context holds only in registers survive");
      Register_Routine
        (T, Test_Switch_On_Unregistered_Thread'Access,
         "a thread the collector does not know can switch");
      Register_Routine
        (T, Test_Switch_Attaches_Foreign_Registered_Thread'Access,
         "a thread registered with libgc directly is scanned once it"
         & " switches");
      Register_Routine
        (T, Test_Entry_Returns_Tail_Yields'Access,
         "Trampoline tail-stub yields control back to the spawner "
         & "when the user's entry returns without an explicit "
         & "Switch_To (rather than falling off the end of the "
         & "cothread, which is libco-undefined)");
      Register_Routine
        (T, Test_Context_Moves_Between_Threads'Access,
         "a context parked on one thread resumes on another, keeping"
         & " its secondary stack, its exception handler and its"
         & " collected memory");
   end Register_Tests;

   procedure Test_Make_Free_Round_Trip
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      C : Context;
   begin
      --  Reset shared state so a prior test's leftover doesn't
      --  bleed into this one (test order is not contractual under
      --  AUnit, but defensive resets keep failures localised).
      Two_Context_Ran := False;

      for I in 1 .. 1_000 loop
         Make (C, Two_Context_Hello'Access);
         Assert (C /= Null_Context,
                 "Make returned Null_Context on iteration "
                 & I'Image);
         Free (C);
         Assert (C = Null_Context,
                 "Free did not zero the handle on iteration "
                 & I'Image);
      end loop;
   end Test_Make_Free_Round_Trip;

   procedure Test_Two_Context_Switch
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Hello_Ctx : Context;
   begin
      Two_Context_Ran := False;
      Main_Ctx := Active;
      Make (Hello_Ctx, Two_Context_Hello'Access);
      Switch_To (Hello_Ctx);

      --  Control resumes here only after Two_Context_Hello yields
      --  back via Switch_To (Main_Ctx). If the trampoline never
      --  ran, Two_Context_Ran is still False; if Hello_Ctx leaked
      --  control somewhere else, we never reach this line at all
      --  (the test would hang and CI's harness time-out would fire).
      Assert (Two_Context_Ran,
              "Two_Context_Hello did not run inside the cothread");

      Free (Hello_Ctx);
   end Test_Two_Context_Switch;

   procedure Test_Ping_Pong_1M_Iterations
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      use type Ada.Real_Time.Time, Ada.Real_Time.Time_Span;

      Started, Finished : Ada.Real_Time.Time;
      Elapsed_Ms        : Duration;

      Wall_Clock_Budget_Ms : constant := 1_000;  --  1 s ceiling.
   begin
      Iter_Count  := 0;
      Target_Iter := 1_000_000;
      Main_Ctx    := Active;

      Make (Ping_Ctx, Ping'Access);
      Make (Pong_Ctx, Pong'Access);

      Started := Ada.Real_Time.Clock;
      Switch_To (Ping_Ctx);
      Finished := Ada.Real_Time.Clock;

      Elapsed_Ms := Ada.Real_Time.To_Duration (Finished - Started)
                    * 1_000.0;

      Assert (Iter_Count = Target_Iter,
              "ping-pong stopped early: Iter_Count="
              & Iter_Count'Image
              & " Target_Iter=" & Target_Iter'Image);

      Assert (Elapsed_Ms < Duration (Wall_Clock_Budget_Ms),
              "ping-pong wall-clock"
              & Elapsed_Ms'Image & " ms exceeded budget"
              & Integer'Image (Wall_Clock_Budget_Ms) & " ms");

      --  Surface the actual time into the AUnit log. Useful for
      --  watching the trend over libco / libgc / GCC version
      --  bumps; not asserted because the contract is "< 1 s",
      --  not "= constant".
      Ada.Text_IO.Put_Line
        ("    [info] ping-pong" & Elapsed_Ms'Image & " ms / "
         & Target_Iter'Image & " iterations");

      Free (Ping_Ctx);
      Free (Pong_Ctx);
   end Test_Ping_Pong_1M_Iterations;

   procedure Test_Free_Null_Context
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      C : Context := Null_Context;
   begin
      --  Documented no-op; mostly checks we don't dereference Null,
      --  don't raise, and leave the handle in its Null state.
      Free (C);
      Assert (C = Null_Context,
              "Free (Null_Context) altered the handle");
   end Test_Free_Null_Context;

   procedure Test_Parked_Context_Stack_Is_Scanned
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      C    : Context;
      Kept : Natural;
   begin
      Gada.Core.Memory.Initialize;
      Hold_Intact := 0;
      Main_Ctx := Active;
      Make (C, Hold_Cells'Access);
      Switch_To (C);
      --  Hold_Cells is parked at its Switch_To (Main_Ctx).
      Gada.Core.Memory.Collect;
      Kept := N_Cells - Collected_Count (Hold_Refs);
      Switch_To (C);  --  Hold_Cells checks its cells and returns.
      Free (C);
      Assert (Kept = N_Cells and then Hold_Intact = N_Cells,
              "cells only on a parked context's stack: kept" & Kept'Image
              & ", intact" & Hold_Intact'Image & " of" & N_Cells'Image);
   end Test_Parked_Context_Stack_Is_Scanned;

   procedure Test_Register_Only_Pointers_Are_Scanned
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      C    : Context;
      Lost : Natural := 0;
   begin
      Gada.Core.Memory.Initialize;
      Main_Ctx := Active;
      --  Allocated on the driver's stack, so the context's stack never
      --  holds a stale copy of the address.
      for I in 1 .. N_Held loop
         Allocate_Hidden (I);
      end loop;
      Make (C, Register_Holder'Access);
      Switch_To (C);
      Gada.Core.Memory.Collect;
      for R of Register_Refs loop
         if Gada.Core.Memory.Observers.Is_Collected (R) then
            Lost := @ + 1;
         end if;
      end loop;
      Switch_To (C);
      Free (C);
      Assert (Lost = 0,
              "cells held only in a parked context's callee-saved"
              & " registers: collected" & Lost'Image
              & " of" & N_Held'Image);
   end Test_Register_Only_Pointers_Are_Scanned;

   Driver_Refs : Ref_Array;

   procedure Test_Collect_On_A_Context_Scans_Both_Stacks
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      C      : Context;
      Cells  : Addr_Array;
      Kept   : Natural;
   begin
      Gada.Core.Memory.Initialize;
      Here_Kept := 0;
      Here_Intact := 0;
      Fill (Cells, Driver_Refs);
      Make (C, Collect_Here'Access);
      Switch_To (C);  --  collects on C's stack, then returns here.
      Kept := N_Cells - Collected_Count (Driver_Refs);
      Free (C);
      Assert (Here_Kept = N_Cells and then Here_Intact = N_Cells,
              "cells on the running context's stack: kept"
              & Here_Kept'Image & ", intact" & Here_Intact'Image
              & " of" & N_Cells'Image);
      Assert (Kept = N_Cells and then Intact_Count (Cells) = N_Cells,
              "cells on the thread's own stack, parked while a context"
              & " collected: kept" & Kept'Image & " of" & N_Cells'Image);
   end Test_Collect_On_A_Context_Scans_Both_Stacks;

   procedure Test_Entry_Returns_Tail_Yields
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      C : Context;
   begin
      Quiet_Entry_Ran := False;
      Make (C, Quiet_Entry'Access);
      --  Switch_To records the test driver's address as Quiet_Entry's
      --  exit context. Quiet_Entry sets the flag and returns; the
      --  Trampoline's tail loop then Co_Switches back here. If the
      --  tail-stub regressed, this test would hang (CI harness
      --  time-out fires) or crash inside libco's "fell off the end"
      --  undefined-behaviour territory.
      Switch_To (C);
      Assert (Quiet_Entry_Ran,
              "Quiet_Entry did not run inside the cothread");
      Free (C);
   end Test_Entry_Returns_Tail_Yields;

   --  ## A context that changes threads (ADR-0014)
   --
   --  Mover runs on a context that two tasks resume in turn, so every
   --  hop continues on the other thread. Across each hop it holds what
   --  a goroutine holds when it parks: a String on its secondary stack,
   --  a collected block only its stack points at, and an exception
   --  handler it is inside of (it re-raises after the hop). A third
   --  task collects throughout. The context never returns: its exit
   --  target is the first thread's own context, which only that thread
   --  may resume.

   package STC renames Ada.Synchronous_Task_Control;

   Move_Hops : constant := 2_000;

   Mover_Ctx      : Context := Null_Context;
   Mover_Resumer  : Context := Null_Context with Volatile;
   Mover_Done     : Boolean := False with Atomic;
   Mover_Failures : Natural := 0 with Atomic;
   Mover_Moves    : Natural := 0 with Atomic;
   Mover_Stale    : Natural := 0 with Atomic;

   --  A plain thread-local variable, read the way Thread_Local exists
   --  to prevent. How often it reads stale is printed, not asserted:
   --  it depends on the compiler and the optimisation level.
   Plain_Slot : System.Storage_Elements.Integer_Address := 0;
   pragma Thread_Local_Storage (Plain_Slot);
   Mover_Plain_Stale : Natural := 0 with Atomic;
   Mover_Turn     : array (1 .. 2) of STC.Suspension_Object;

   Move_Probe : exception;

   function Pthread_Self return System.Address
     with Import, Convention => C, External_Name => "pthread_self";

   function Move_Label (N : Natural) return String is
     ("hop" & N'Image & " carries this text across the move");

   procedure Mover;

   procedure Mover is
      use type System.Address;
      Last : System.Address := Pthread_Self;
      use type System.Storage_Elements.Integer_Address;
      Slot_Before  : System.Address;
      Plain_Before : System.Storage_Elements.Integer_Address;
   begin
      for I in 1 .. Move_Hops loop
         declare
            S    : constant String := Move_Label (I);
            P    : constant System.Address :=
              Gada.Core.Memory.Allocate (64);
            Cell : Integer with Import, Address => P;
         begin
            Cell := I;
            begin
               raise Move_Probe with S;
            exception
               when E : Move_Probe =>
                  Slot_Before := Gada.Async.Thread_Local.Get;
                  Plain_Before := Plain_Slot;
                  Switch_To (Mover_Resumer);
                  if Plain_Slot = Plain_Before then
                     Mover_Plain_Stale := Mover_Plain_Stale + 1;
                  end if;
                  --  The other Runner resumed us, so the slot read now
                  --  must be that thread's. A stale read is the
                  --  compiler reusing the address it worked out before
                  --  the switch (see Gada.Async.Thread_Local).
                  if Gada.Async.Thread_Local.Get = Slot_Before then
                     Mover_Stale := Mover_Stale + 1;
                  end if;
                  if Ada.Exceptions.Exception_Message (E) /= S then
                     Mover_Failures := Mover_Failures + 1;
                  end if;
                  begin
                     raise;
                  exception
                     when E2 : Move_Probe =>
                        if Ada.Exceptions.Exception_Message (E2)
                          /= Move_Label (I)
                        then
                           Mover_Failures := Mover_Failures + 1;
                        end if;
                  end;
            end;
            if S /= Move_Label (I) or else Cell /= I then
               Mover_Failures := Mover_Failures + 1;
            end if;
            if Pthread_Self /= Last then
               Mover_Moves := Mover_Moves + 1;
               Last := Pthread_Self;
            end if;
         end;
      end loop;
      Mover_Done := True;
      loop
         Switch_To (Mover_Resumer);
      end loop;
   end Mover;

   procedure Test_Context_Moves_Between_Threads
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      Mover_Done := False;
      Mover_Failures := 0;
      Mover_Moves := 0;
      Mover_Stale := 0;
      Mover_Plain_Stale := 0;
      Make (Mover_Ctx, Mover'Access, 256 * 1024);
      declare
         task type Runner (Me, Other : Positive);
         task body Runner is
         begin
            Gada.Core.Memory.Register_Thread;
            Gada.Async.Thread_Local.Set (Mover_Turn (Me)'Address);
            Plain_Slot :=
              System.Storage_Elements.To_Integer (Mover_Turn (Me)'Address);
            loop
               STC.Suspend_Until_True (Mover_Turn (Me));
               exit when Mover_Done;
               Mover_Resumer := Active;
               Switch_To (Mover_Ctx);
               --  Mover is parked inside its handler. Raise and handle
               --  something else on this thread before it resumes: its
               --  own occurrence must not be disturbed.
               begin
                  raise Constraint_Error with "the runner's own";
               exception
                  when Constraint_Error =>
                     null;
               end;
               --  Back here, Mover's registers are saved: the other
               --  thread may resume it.
               STC.Set_True (Mover_Turn (Other));
            end loop;
            STC.Set_True (Mover_Turn (Other));
            Gada.Core.Memory.Unregister_Thread;
         end Runner;

         task Collector;
         task body Collector is
         begin
            Gada.Core.Memory.Register_Thread;
            while not Mover_Done loop
               Gada.Core.Memory.Collect;
               delay 0.0002;
            end loop;
            Gada.Core.Memory.Unregister_Thread;
         end Collector;

         A : Runner (1, 2);
         B : Runner (2, 1);
      begin
         STC.Set_True (Mover_Turn (1));
      end;
      STC.Set_False (Mover_Turn (1));
      STC.Set_False (Mover_Turn (2));
      Free (Mover_Ctx);
      Assert (Mover_Failures = 0,
              "state lost across a move:" & Mover_Failures'Image);
      Ada.Text_IO.Put_Line
        ("    [info] a plain thread-local variable read stale on"
         & Mover_Plain_Stale'Image & " of" & Integer'Image (Move_Hops)
         & " moves");
      Assert (Mover_Stale = 0,
              "Thread_Local.Get read the slot of the thread the context"
              & " had left:" & Mover_Stale'Image);
      Assert (Mover_Moves = Move_Hops,
              "hops that changed thread:" & Mover_Moves'Image
              & " of" & Move_Hops'Image);
   end Test_Context_Moves_Between_Threads;

end Context_Suite;
