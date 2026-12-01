--  Body of Process_Suite — see spec for test rationale.

with AUnit.Assertions; use AUnit.Assertions;

with Gada.Core.Process;

package body Process_Suite is

   package Process renames Gada.Core.Process;

   Exit_Called : exception;
   Last_Code   : Integer := -1;

   procedure Record_Exit (Code : Integer) is
   begin
      Last_Code := Code;
      raise Exit_Called;
   end Record_Exit;

   --  A handler that returns: Finish and Exit_Main then return too
   --  (only the OS_Exit default never returns).
   procedure Record_Only (Code : Integer) is
   begin
      Last_Code := Code;
   end Record_Only;

   overriding function Name
     (T : Process_Test) return AUnit.Message_String is
     (AUnit.Format ("Gada.Core.Process suite"));

   overriding procedure Register_Tests (T : in out Process_Test) is
      use AUnit.Test_Cases.Registration;
   begin
      Register_Routine (T, Test_Exit_Main'Access, "Exit_Main exits 0");
      Register_Routine
        (T, Test_Unhandled'Access, "Unhandled reports and exits 2");
      Register_Routine
        (T, Test_Unhandled_Panic'Access,
         "Unhandled_Panic reports and exits 2");
      Register_Routine (T, Test_Finish_Code'Access, "Finish passes code");
      Register_Routine
        (T, Test_Runtime_Error_Text'Access,
         "Runtime_Error_Text is Go's runtime-error wording");
   end Register_Tests;

   procedure Test_Exit_Main (T : in out AUnit.Test_Cases.Test_Case'Class) is
   begin
      Process.Set_Exit_Handler (Record_Exit'Access);
      Last_Code := -1;
      begin
         Process.Exit_Main;
         Assert (False, "Exit_Main must not return");
      exception
         when Exit_Called =>
            null;
      end;
      Process.Set_Exit_Handler (Record_Only'Access);
      Last_Code := -1;
      Process.Exit_Main;
      --  A goroutine still unwinding a panic: Exit_Main gives it a
      --  bounded time to report (and exit 2) before exiting 0 itself.
      Process.Panic_Begins;
      Assert (Process.Running_Panics = 1, "one panic unwinding");
      Last_Code := -1;
      Process.Exit_Main;
      Assert (Last_Code = 0, "exits 0 once the wait runs out");
      Process.Panic_Ends;
      Assert (Process.Running_Panics = 0, "none unwinding");
      Process.Set_Exit_Handler (null);
      Assert (Last_Code = 0, "main return exits 0");
   end Test_Exit_Main;

   Stack_Msg : aliased constant String := "stack overflow";
   Heap_Msg  : aliased constant String := "heap exhausted";
   Fatal_Messages : constant array (1 .. 2) of access constant String :=
     [Stack_Msg'Access, Heap_Msg'Access];

   procedure Test_Unhandled (T : in out AUnit.Test_Cases.Test_Case'Class) is
   begin
      Process.Set_Exit_Handler (Record_Exit'Access);
      for With_Message in Boolean loop
         Last_Code := -1;
         begin
            begin
               if With_Message then
                  raise Constraint_Error with "process_suite: expected";
               else
                  raise Constraint_Error with "";
               end if;
            exception
               when E : Constraint_Error =>
                  Process.Unhandled (E);
            end;
            Assert (False, "Unhandled must not return");
         exception
            when Exit_Called =>
               null;
         end;
         Assert (Last_Code = Process.Panic_Exit_Status,
                 "unrecovered panic exits 2");
      end loop;
      --  Storage_Error is Go's fatal error (stack overflow, or out of
      --  memory): Fatal's report, exit 2.
      for Msg of Fatal_Messages loop
         Last_Code := -1;
         begin
            begin
               raise Storage_Error with Msg.all;
            exception
               when E : Storage_Error =>
                  Assert (Process.Is_Fatal (E), "Storage_Error is fatal");
                  Process.Unhandled (E);
            end;
            Assert (False, "Unhandled must not return");
         exception
            when Exit_Called =>
               null;
         end;
         Assert (Last_Code = Process.Panic_Exit_Status, "fatal exits 2");
      end loop;
      Process.Set_Exit_Handler (null);
   end Test_Unhandled;

   procedure Test_Unhandled_Panic
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      Go_Panic : exception;
   begin
      Process.Set_Exit_Handler (Record_Exit'Access);
      Last_Code := -1;
      begin
         begin
            raise Go_Panic with "42";
         exception
            when E : Go_Panic =>
               Process.Unhandled_Panic (E);
         end;
         Assert (False, "Unhandled_Panic must not return");
      exception
         when Exit_Called =>
            null;
      end;
      Assert (Last_Code = Process.Panic_Exit_Status,
              "unrecovered panic exits 2");
      --  With a handler that returns, Unhandled_Panic returns too
      --  (only the OS_Exit default never returns).
      Process.Set_Exit_Handler (Record_Only'Access);
      Last_Code := -1;
      begin
         raise Go_Panic with "7";
      exception
         when E : Go_Panic =>
            Process.Unhandled_Panic (E);
      end;
      Process.Set_Exit_Handler (null);
      Assert (Last_Code = Process.Panic_Exit_Status,
              "returning handler still sees exit 2");
   end Test_Unhandled_Panic;

   procedure Test_Finish_Code (T : in out
      AUnit.Test_Cases.Test_Case'Class) is
   begin
      Process.Set_Exit_Handler (Record_Exit'Access);
      begin
         Process.Finish (7);
      exception
         when Exit_Called =>
            null;
      end;
      Process.Set_Exit_Handler (null);
      Assert (Last_Code = 7, "Finish forwards the status");
   end Test_Finish_Code;

   procedure Test_Runtime_Error_Text
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      --  Runtime_Error_Text of a Constraint_Error with message Msg.
      function Text (Msg : String) return String;
      function Text (Msg : String) return String is
      begin
         raise Constraint_Error with Msg;
      exception
         when E : Constraint_Error =>
            return Process.Runtime_Error_Text (E);
      end Text;

      procedure Check (Msg, Want : String);
      procedure Check (Msg, Want : String) is
         Got : constant String := Text (Msg);
      begin
         Assert (Got = Want, "for """ & Msg & """ got """ & Got & """");
      end Check;
   begin
      Check ("main.adb:12 divide by zero",
             "runtime error: integer divide by zero");
      Check ("main.ads:3 index check failed",
             "runtime error: index out of range");
      Check ("x.adb:9 access check failed",
             "runtime error: invalid memory address or nil pointer"
             & " dereference");
      Check ("index out of range [5] with length 3",
             "runtime error: index out of range [5] with length 3");
      Check ("t.adb:1 range check failed",
             "runtime error: range check failed");
      --  Go's plain run-time panics carry no "runtime error: " prefix.
      Check (Process.Send_On_Closed, "send on closed channel");
      Check (Process.Close_Of_Closed, "close of closed channel");
      Check (Process.Close_Of_Nil, "close of nil channel");
      Check ("notafile:1 x", "runtime error: notafile:1 x");
      Check (" lead", "runtime error:  lead");
      Check ("interface conversion: interface {} is string, not int",
             "interface conversion: interface {} is string, not int");
      Check ("", "runtime error: CONSTRAINT_ERROR");
      --  Unhandled_Panic with Go's report text exits 2.
      Process.Set_Exit_Handler (Record_Only'Access);
      Last_Code := -1;
      begin
         raise Constraint_Error;
      exception
         when E : Constraint_Error =>
            Process.Unhandled_Panic ("10 [recovered]", E);
      end;
      Process.Set_Exit_Handler (null);
      Assert (Last_Code = Process.Panic_Exit_Status, "exits 2");
   end Test_Runtime_Error_Text;

end Process_Suite;
