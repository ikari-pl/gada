--  Panic_Suite body — see spec for test rationale.

with Ada.Characters.Latin_1;
with Ada.Exceptions;
with Ada.Strings.Unbounded;
with AUnit.Assertions; use AUnit.Assertions;

with Gada.Core.Process;

with Gada.Async.Channels;
with Gada.Core.Defer;
with Gada.Core.Panic;

package body Panic_Suite is

   --  Single instantiation — Integer payload, Default = 0 — used
   --  across the suite. Compiler-emit will instantiate the
   --  generic once per transpiled program with that program's
   --  panic-value type.
   --  Image without Ada's leading blank, as Go prints a panic value.
   function Int_Image (V : Integer) return String;
   --  A panic value whose image fails (as a Go value whose String()
   --  or Error() method panics), to test that the report propagates it.
   Unprintable : constant Integer := Integer'First;
   function Int_Image (V : Integer) return String is
      S : constant String := V'Image;
   begin
      if V = Unprintable then
         raise Constraint_Error with "panic_suite: unprintable value";
      end if;
      return (if S (S'First) = ' ' then S (S'First + 1 .. S'Last) else S);
   end Int_Image;

   --  The text the last runtime-error panic value was built from; the
   --  value itself is -1 (an Integer payload cannot hold the text).
   Last_Text : Ada.Strings.Unbounded.Unbounded_String;

   function Int_Of_Text (Text : String) return Integer;
   function Int_Of_Text (Text : String) return Integer is
   begin
      Last_Text := Ada.Strings.Unbounded.To_Unbounded_String (Text);
      return -1;
   end Int_Of_Text;

   package Int_Panic is new Gada.Core.Panic
     (Payload_Type       => Integer,
      Default            => 0,
      Image              => Int_Image,
      From_Runtime_Error => Int_Of_Text);

   --  Gada.Core.Process exit seam: record the code and return.
   Last_Code : Integer := -1;
   procedure Record_Only (Code : Integer);
   procedure Record_Only (Code : Integer) is
   begin
      Last_Code := Code;
   end Record_Only;

   --  Drop every pending panic so the next test starts clean.
   procedure Drain;
   procedure Drain is
   begin
      while Int_Panic.Is_Panicking loop
         declare
            Discard : constant Integer := Int_Panic.Recover;
            pragma Unreferenced (Discard);
         begin
            null;
         end;
      end loop;
   end Drain;

   ---------------------------------------------------------------
   --  Mutable state captured by deferred Recover-procedures.
   ---------------------------------------------------------------

   Recovered_Value : Integer := 0;

   procedure Capture_Recovered;
   --  Forward decl — `-gnatys` requires every body to follow a
   --  visible spec, even within a package body.

   procedure Capture_Recovered is
   begin
      Recovered_Value := Int_Panic.Recover;
   end Capture_Recovered;

   ---------------------------------------------------------------
   --  AUnit boilerplate
   ---------------------------------------------------------------

   overriding function Name
     (T : Panic_Test) return AUnit.Message_String is
     (AUnit.Format ("Gada.Core.Panic suite"));

   overriding procedure Register_Tests (T : in out Panic_Test) is
      use AUnit.Test_Cases.Registration;
   begin
      Register_Routine
        (T, Test_Panic_And_Recover'Access,
         "Do_Panic + Recover round-trips the payload");
      Register_Routine
        (T, Test_Recover_When_Not_Panicking'Access,
         "Recover with no panic in flight returns Default");
      Register_Routine
        (T, Test_Nested_Panics_LIFO'Access,
         "Nested panics surface in LIFO order");
      Register_Routine
        (T, Test_Pending_Stack_Overflow'Access,
         "The pending stack grows past its initial 16 entries");
      Register_Routine
        (T, Test_Defer_Recovers_Panic'Access,
         "Defer_Block + Recover catches in-flight panic");
      Register_Routine
        (T, Test_Recover_Token'Access,
         "Recover (Token) obeys Go's direct-deferred-call rule");
      Register_Routine
        (T, Test_Capture'Access,
         "Capture turns a runtime error into a pending panic");
      Register_Routine
        (T, Test_Deferred_Raise'Access,
         "Deferred_Raise aborts the frame's older panics");
      Register_Routine
        (T, Test_Settle'Access,
         "Settle propagates, returns or re-raises at frame exit");
      Register_Routine
        (T, Test_Main_Exit'Access,
         "Main_Exit reports an unrecovered panic and exits 2");
   end Register_Tests;

   ---------------------------------------------------------------
   --  Tests
   ---------------------------------------------------------------

   --  Do_Panic (V)'s occurrence carries V's image without Ada's
   --  leading blank, which Gada.Core.Process.Unhandled_Panic prints
   --  as Go's "panic: <v>".
   procedure Check_Message (V : Integer; Want : String);

   procedure Check_Message (V : Integer; Want : String) is
      Ignored : Integer;
   begin
      Int_Panic.Do_Panic (V);
   exception
      when E : Int_Panic.Panicking =>
         Ignored := Int_Panic.Recover;
         Assert (Ada.Exceptions.Exception_Message (E) = Want,
                 "panic message should be """ & Want & """, got """
                 & Ada.Exceptions.Exception_Message (E) & """");
   end Check_Message;

   procedure Test_Panic_And_Recover
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Got    : Integer := -1;
      Caught : Boolean := False;
   begin
      begin
         Int_Panic.Do_Panic (123);
      exception
         when Int_Panic.Panicking =>
            Caught := True;
            Got := Int_Panic.Recover;
      end;
      Assert (Caught, "Panicking exception should be raised");
      Assert (Got = 123, "Recover should return the panic payload");
      Assert (not Int_Panic.Is_Panicking,
              "Panic state should be cleared after Recover");
      Check_Message (123, "123");
      Check_Message (-5, "-5");
   end Test_Panic_And_Recover;

   procedure Test_Recover_When_Not_Panicking
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      Assert (Int_Panic.Recover = 0,
              "Recover with no panic in flight should return Default");
      Assert (not Int_Panic.Is_Panicking,
              "Is_Panicking should be False after a no-op Recover");
   end Test_Recover_When_Not_Panicking;

   procedure Test_Nested_Panics_LIFO
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Outer_Got : Integer := -1;
      Inner_Got : Integer := -1;
   begin
      begin
         Int_Panic.Do_Panic (10);  -- outer panic
      exception
         when Int_Panic.Panicking =>
            --  We are mid-unwind on the outer panic. Trigger an
            --  inner panic; recover it; then recover the outer.
            begin
               Int_Panic.Do_Panic (20);  -- inner panic
            exception
               when Int_Panic.Panicking =>
                  Inner_Got := Int_Panic.Recover;
            end;
            Outer_Got := Int_Panic.Recover;
      end;
      Assert (Inner_Got = 20,
              "Inner Recover should return inner payload (20)");
      Assert (Outer_Got = 10,
              "Outer Recover should return outer payload (10)");
      Assert (not Int_Panic.Is_Panicking,
              "All panics should be cleared after both Recovers");
   end Test_Nested_Panics_LIFO;

   procedure Test_Pending_Stack_Overflow
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Depth_Seen : Natural := 0;

      --  Recursive helper that panics N times deep without
      --  recovering: each frame pushes one panic and its handler
      --  goes one level deeper, so N panics are pending at the end.
      procedure Push_N (N : Natural);

      procedure Push_N (N : Natural) is
      begin
         if N = 0 then
            Depth_Seen := Int_Panic.Depth;
            return;
         end if;
         begin
            Int_Panic.Do_Panic (N);
         exception
            when Int_Panic.Panicking =>
               Push_N (N - 1);
         end;
      end Push_N;

   begin
      --  The stack starts with room for 16 and grows (twice here):
      --  Go has no nesting limit, and an overflow error would be a
      --  runtime error a deferred recover() could stop.
      Push_N (40);
      Assert (Depth_Seen = 40, "40 nested panics are all pending");
      --  They pop in LIFO order, the grown copies intact.
      for I in 1 .. 40 loop
         Assert (Int_Panic.Recover = I, "LIFO after growing");
      end loop;
      Assert (not Int_Panic.Is_Panicking, "drained");
   end Test_Pending_Stack_Overflow;

   procedure Test_Defer_Recovers_Panic
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      --  This is the end-to-end shape compiler-emit produces for
      --  Go's `defer func() { recover() }(); panic(...)` idiom.
      Recovered_Value := 0;
      begin
         declare
            D : Gada.Core.Defer.Defer_Block
              (Op => Capture_Recovered'Access);
            pragma Unreferenced (D);
         begin
            Int_Panic.Do_Panic (777);
         end;
         --  Defer_Block's Finalize ran during unwind and called
         --  Recover via Capture_Recovered, which captured 777
         --  and cleared the panic state. Ada's exception
         --  machinery still has the in-flight Panicking
         --  exception, though — see ADR-0006 / spec for why
         --  the wrapper-around-function pattern is needed at the
         --  compiler-emit layer to fully match Go's semantics.
      exception
         when Int_Panic.Panicking =>
            null;  -- compiler-emit's per-function catch-all
      end;
      Assert (Recovered_Value = 777,
              "Defer-installed Recover should have captured the"
              & " panic payload during unwind");
      Assert (not Int_Panic.Is_Panicking,
              "Panic state should be cleared by the deferred Recover");
   end Test_Defer_Recovers_Panic;

   procedure Test_Recover_Token
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Base  : constant Natural := Int_Panic.Depth;
      Token : Natural;
   begin
      Assert (Int_Panic.Take_Recover_Token = 0, "no token armed");
      Assert (Int_Panic.Recover (0) = 0, "an unarmed recover is nil");
      begin
         Int_Panic.Do_Panic (5);
      exception
         when Int_Panic.Panicking =>
            --  A deferred call of the frame runs because of the panic.
            Int_Panic.Arm_Recover (Base);
            Token := Int_Panic.Take_Recover_Token;
            Assert (Token = Base + 1, "armed for the in-flight panic");
            Assert (Int_Panic.Take_Recover_Token = 0,
                    "the token is taken once: a helper cannot see it");
            Assert (Int_Panic.Recover (Token) = 5, "recover stops it");
            Assert (Int_Panic.Recover (Token) = 0,
                    "a second recover in the same call is nil");
            Int_Panic.Disarm_Recover;
      end;
      Assert (Int_Panic.Depth = Base, "recovered");
      --  A frame with no panic newer than its base arms nothing (a
      --  deferred call run by a normal return).
      begin
         Int_Panic.Do_Panic (6);
      exception
         when Int_Panic.Panicking =>
            Int_Panic.Arm_Recover (Base + 1);
            Assert (Int_Panic.Take_Recover_Token = 0,
                    "normal-return deferred call: no token");
            Drain;
      end;
   end Test_Recover_Token;

   procedure Test_Capture (T : in out AUnit.Test_Cases.Test_Case'Class) is
      pragma Unreferenced (T);
      use type Ada.Strings.Unbounded.Unbounded_String;
   begin
      begin
         raise Constraint_Error with "main.adb:12 divide by zero";
      exception
         when E : Constraint_Error =>
            Assert (Int_Panic.Is_Go_Panic (E), "a runtime error panics");
            Int_Panic.Capture (E);
      end;
      Assert (Int_Panic.Depth = 1, "captured as a pending panic");
      Assert (Last_Text = "runtime error: integer divide by zero",
              "its value comes from Go's runtime-error text");
      Assert (Int_Panic.Recover = -1, "the runtime-error value");
      --  A closed-channel operation is a Go run-time panic too.
      begin
         raise Gada.Async.Channels.Channel_Closed
           with Gada.Core.Process.Send_On_Closed;
      exception
         when E : Gada.Async.Channels.Channel_Closed =>
            Assert (Int_Panic.Is_Go_Panic (E), "send on closed panics");
            Int_Panic.Capture (E);
      end;
      Assert (Int_Panic.Depth = 1
              and then Last_Text = "send on closed channel",
              "captured with Go's plain text");
      Drain;
      begin
         raise Program_Error;
      exception
         when E : Program_Error =>
            Assert (not Int_Panic.Is_Go_Panic (E),
                    "Program_Error is not a Go panic");
            Int_Panic.Capture (E);
      end;
      begin
         Int_Panic.Do_Panic (1);
      exception
         when E : Int_Panic.Panicking =>
            Assert (Int_Panic.Is_Go_Panic (E), "Panicking is");
            Int_Panic.Capture (E);  -- already pending: no second push
      end;
      Assert (Int_Panic.Depth = 1, "only the Do_Panic value is pending");
      Assert (Int_Panic.Message = "1", "Message of a lone panic");
      Drain;
      Assert (Int_Panic.Message = "", "no panic: empty Message");
   end Test_Capture;

   procedure Test_Deferred_Raise
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Sep      : constant String :=
        Ada.Characters.Latin_1.LF & Ada.Characters.Latin_1.HT & "panic: ";
      Panicked : Boolean := False;
      Token    : Natural;
      Got      : Integer;
   begin
      --  Not a Go panic: state untouched.
      begin
         raise Program_Error;
      exception
         when E : Program_Error =>
            Int_Panic.Deferred_Raise (E, 0, Panicked);
      end;
      Assert (not Panicked and then Int_Panic.Depth = 0, "ignored");
      --  A Go panic with nothing pending above the base is left alone.
      begin
         Int_Panic.Do_Panic (1);
      exception
         when E : Int_Panic.Panicking =>
            Int_Panic.Deferred_Raise (E, 1, Panicked);
            Assert (not Panicked, "nothing pending for that frame");
            Drain;
      end;
      --  Panic 10 is in flight; its deferred call panics 20: 20
      --  replaces it, and the report chains them.
      begin
         Int_Panic.Do_Panic (10);
      exception
         when Int_Panic.Panicking =>
            begin
               Int_Panic.Do_Panic (20);
            exception
               when E : Int_Panic.Panicking =>
                  Int_Panic.Deferred_Raise (E, 0, Panicked);
            end;
      end;
      Assert (Panicked, "the deferred call panicked");
      Assert (Int_Panic.Depth = 1, "the aborted panic is gone");
      Assert (Int_Panic.Message = "10" & Sep & "20", "aborted chain");
      Assert (Int_Panic.Recover = 20, "the newest panic remains");
      --  The deferred call recovers 10, then panics 20.
      Panicked := False;
      begin
         Int_Panic.Do_Panic (10);
      exception
         when Int_Panic.Panicking =>
            Int_Panic.Arm_Recover (0);
            Token := Int_Panic.Take_Recover_Token;
            Got := Int_Panic.Recover (Token);
            Assert (Got = 10, "recovered 10");
            begin
               Int_Panic.Do_Panic (20);
            exception
               when E : Int_Panic.Panicking =>
                  Int_Panic.Deferred_Raise (E, 0, Panicked);
                  Int_Panic.Disarm_Recover;
            end;
      end;
      Assert (Int_Panic.Message = "10 [recovered]" & Sep & "20",
              "recovered chain, got " & Int_Panic.Message);
      Drain;
      --  The same, but between recovering 10 and panicking 20 the
      --  deferred call runs a function whose own deferred call is armed
      --  and disarmed: that nested Disarm_Recover keeps the outer
      --  call's record, so 20 still follows "10 [recovered]".
      Panicked := False;
      begin
         Int_Panic.Do_Panic (10);
      exception
         when Int_Panic.Panicking =>
            Int_Panic.Arm_Recover (0);
            Token := Int_Panic.Take_Recover_Token;
            Got := Int_Panic.Recover (Token);
            Assert (Got = 10, "recovered 10 again");
            Int_Panic.Arm_Recover (0);
            Int_Panic.Disarm_Recover;
            begin
               Int_Panic.Do_Panic (20);
            exception
               when E : Int_Panic.Panicking =>
                  Int_Panic.Deferred_Raise (E, 0, Panicked);
                  Int_Panic.Disarm_Recover;
            end;
      end;
      Assert (Int_Panic.Message = "10 [recovered]" & Sep & "20",
              "nested disarm kept the record, got " & Int_Panic.Message);
      Drain;
      --  A Disarm_Recover with no level open (state created after the
      --  Arm_Recover that found none) leaves the level at 0.
      Int_Panic.Disarm_Recover;
      Int_Panic.Disarm_Recover;
      --  A runtime error escaping a deferred call becomes the panic.
      Panicked := False;
      begin
         raise Constraint_Error with "index check failed";
      exception
         when E : Constraint_Error =>
            Int_Panic.Deferred_Raise (E, 0, Panicked);
      end;
      Assert (Panicked and then Int_Panic.Depth = 1, "captured");
      Drain;
      --  Two older panics of the frame are aborted by a third, raised
      --  in its deferred call: all three join the report chain.
      Panicked := False;
      begin
         Int_Panic.Do_Panic (1);
      exception
         when Int_Panic.Panicking =>
            begin
               Int_Panic.Do_Panic (2);
            exception
               when Int_Panic.Panicking =>
                  begin
                     Int_Panic.Do_Panic (3);
                  exception
                     when E : Int_Panic.Panicking =>
                        Int_Panic.Deferred_Raise (E, 0, Panicked);
                  end;
            end;
      end;
      Assert (Panicked and then Int_Panic.Depth = 1, "one panic left");
      Assert (Int_Panic.Message = "1" & Sep & "2" & Sep & "3",
              "three-panic chain, got " & Int_Panic.Message);
      Drain;
      --  A value whose image fails: Do_Panic still records it (its
      --  image is only the occurrence's message), and Message, which
      --  renders the report, propagates the failure.
      begin
         Int_Panic.Do_Panic (Unprintable);
      exception
         when Constraint_Error =>
            null;
      end;
      Assert (Int_Panic.Depth = 1, "the unprintable panic is pending");
      begin
         Assert (Int_Panic.Message = "", "must raise");
         Assert (False, "Message must propagate the image's failure");
      exception
         when Constraint_Error =>
            null;
      end;
      Drain;
   end Test_Deferred_Raise;

   procedure Test_Settle (T : in out AUnit.Test_Cases.Test_Case'Class) is
      pragma Unreferenced (T);
      Raised : Boolean;
   begin
      --  Unrecovered: propagate as Panicking.
      begin
         Int_Panic.Do_Panic (7);
      exception
         when E : Int_Panic.Panicking =>
            begin
               Int_Panic.Settle (E, 0, False);
               Assert (False, "Settle must propagate");
            exception
               when F : Int_Panic.Panicking =>
                  Assert (Ada.Exceptions.Exception_Message (F) = "7",
                          "propagated the pending panic");
            end;
      end;
      Drain;
      --  Recovered: return normally.
      begin
         raise Constraint_Error;
      exception
         when E : Constraint_Error =>
            Int_Panic.Settle (E, 0, False);
      end;
      begin
         raise Program_Error;
      exception
         when E : Program_Error =>
            Int_Panic.Settle (E, 0, True);  -- a recovered deferred panic
      end;
      --  Not a Go panic: re-raised.
      Raised := False;
      begin
         begin
            raise Program_Error;
         exception
            when E : Program_Error =>
               Int_Panic.Settle (E, 0, False);
         end;
      exception
         when Program_Error =>
            Raised := True;
      end;
      Assert (Raised, "a genuine Program_Error is re-raised");
   end Test_Settle;

   procedure Test_Main_Exit (T : in out AUnit.Test_Cases.Test_Case'Class) is
      pragma Unreferenced (T);
   begin
      Gada.Core.Process.Set_Exit_Handler (Record_Only'Access);
      Last_Code := -1;
      begin
         Int_Panic.Do_Panic (3);
      exception
         when E : Int_Panic.Panicking =>
            Int_Panic.Main_Exit (E, 0, False);
      end;
      Assert (Last_Code = Gada.Core.Process.Panic_Exit_Status,
              "an unrecovered panic exits 2");
      Drain;
      --  Goroutine_Exit: the same decision for a goroutine's body.
      Last_Code := -1;
      begin
         Int_Panic.Do_Panic (4);
      exception
         when E : Int_Panic.Panicking =>
            Int_Panic.Goroutine_Exit (E);
      end;
      Assert (Last_Code = Gada.Core.Process.Panic_Exit_Status,
              "an unrecovered goroutine panic exits 2");
      Drain;
      --  A runtime error no frame captured (the goroutine had no
      --  deferred calls) is still a crash, not a recovered panic.
      Last_Code := -1;
      begin
         raise Constraint_Error with "divide by zero";
      exception
         when E : Constraint_Error =>
            Int_Panic.Goroutine_Exit (E);
      end;
      Assert (Last_Code = Gada.Core.Process.Panic_Exit_Status,
              "an uncaptured goroutine runtime error exits 2");
      Drain;
      --  A stack overflow is Go's fatal error: Capture ends the program
      --  before the frame's deferred calls run, and pushes nothing.
      Last_Code := -1;
      begin
         raise Storage_Error with "stack overflow";
      exception
         when E : Storage_Error =>
            Int_Panic.Capture (E);
      end;
      Assert (Last_Code = Gada.Core.Process.Panic_Exit_Status
              and then Int_Panic.Depth = 0,
              "a fatal error exits 2 at Capture");
      Assert (Ada.Strings.Unbounded.To_String (Last_Text)
              = "runtime error: integer divide by zero",
              "reported as Go's runtime error");
      Drain;
      Last_Code := -1;
      begin
         raise Constraint_Error;
      exception
         when E : Constraint_Error =>
            Int_Panic.Main_Exit (E, 0, False);
      end;
      Assert (Last_Code = -1, "a recovered panic: main returns");
      begin
         raise Program_Error;
      exception
         when E : Program_Error =>
            Int_Panic.Main_Exit (E, 0, False);
      end;
      Gada.Core.Process.Set_Exit_Handler (null);
      Assert (Last_Code = Gada.Core.Process.Panic_Exit_Status,
              "a non-panic exception is reported and exits 2");
   end Test_Main_Exit;

end Panic_Suite;
