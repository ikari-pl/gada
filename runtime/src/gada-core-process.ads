--  Gada.Core.Process — Go process-exit semantics for generated mains.
--
--  Go ends the process as soon as main returns: goroutines still
--  running, parked or sleeping, and pending timers, are simply
--  abandoned. Ada instead makes the environment task wait for every
--  library-level task before the program ends (and an unhandled
--  exception in the main subprogram waits the same way before the
--  last-chance handler reports it), so a generated main that merely
--  returned would hang on a parked goroutine or a live ticker. The
--  generated main therefore finishes through this package
--  (docs/adr/0011-go-main-return-exit.md):
--
--    * Exit_Main — main's body and defers completed: flush standard
--      output/error and terminate with status 0 at once.
--    * Unhandled / Unhandled_Panic — a runtime error or an
--      unrecovered panic escaped main: print Go's "panic: ..." report
--      to standard error and terminate with Go's panic status, 2.
--
--  Lives in Gada.Core (not Gada.Async) so programs without goroutines
--  still link without the scheduler.

with Ada.Exceptions;

package Gada.Core.Process is

   --  Go's exit status for an unrecovered panic / runtime error.
   Panic_Exit_Status : constant := 2;

   --  Flush Ada.Text_IO's standard output and error, then terminate
   --  the process with Code via the exit handler (GNAT.OS_Lib.OS_Exit
   --  unless a test installed another). Does not wait for any task.
   procedure Finish (Code : Integer);

   --  Go: main returned normally. Finish (0) — but, as Go's
   --  runtime.main does, first give a goroutine that is unwinding a
   --  panic (running its deferred calls) a bounded time to finish:
   --  if nothing recovers it, it reports the panic and ends the
   --  process with status 2 first. Without this, a panicking
   --  goroutine whose deferred call wakes main (`defer wg.Done()`)
   --  let main return and exit 0 before the report.
   procedure Exit_Main;

   --  Go's runningPanicDefers: a goroutine (or main) starts unwinding
   --  a panic (its first pending panic), or stops (the last one was
   --  recovered, or it was reaped). Gada.Core.Panic calls these.
   procedure Panic_Begins;
   procedure Panic_Ends;

   --  Goroutines unwinding a panic right now.
   function Running_Panics return Natural;

   --  Go: a runtime error (any Ada exception other than a Go panic:
   --  a failed index, range or overflow check, ...) escaped main.
   --  Report it on standard error the way Go reports one — first line
   --  "panic: " & Runtime_Error_Text (E) — followed by GNAT's own line
   --  ("raised NAME : message"), then Finish (Panic_Exit_Status).
   procedure Unhandled (E : Ada.Exceptions.Exception_Occurrence);

   --  Go's fatal errors, which run no deferred calls and cannot be
   --  recovered: a Storage_Error (stack overflow, or out of memory).
   function Is_Fatal
     (E : Ada.Exceptions.Exception_Occurrence) return Boolean;

   --  Report the fatal error E as Go does ("runtime: goroutine stack
   --  exceeds 1000000000-byte limit" then "fatal error: stack
   --  overflow"; "fatal error: runtime: out of memory"), then GNAT's
   --  line, then Finish (Panic_Exit_Status). Unhandled calls it for a
   --  fatal E; Gada.Core.Panic.Capture calls it before a frame's
   --  deferred calls could run.
   procedure Fatal (E : Ada.Exceptions.Exception_Occurrence);

   --  Go: a `panic(v)` escaped main. E is a Gada.Core.Panic
   --  Panicking occurrence, whose message is v's image: report
   --  "panic: <v>" on standard error, then Finish (Panic_Exit_Status).
   procedure Unhandled_Panic (E : Ada.Exceptions.Exception_Occurrence);

   --  Go: a panic escaped main and Message is Go's report text for it
   --  (the panic value, preceded by any panics it aborted or followed:
   --  "10 [recovered]" & LF & HT & "panic: 20"). Report "panic: " &
   --  Message, then GNAT's line for E (the Ada occurrence that carried
   --  it), then Finish (Panic_Exit_Status).
   procedure Unhandled_Panic
     (Message : String; E : Ada.Exceptions.Exception_Occurrence);

   --  Go's error text for the runtime error that the Ada exception E
   --  raised: "runtime error: " followed by Go's wording for a failed
   --  check GNAT reports ("integer divide by zero", "index out of
   --  range", "invalid memory address or nil pointer dereference"),
   --  else E's message with GNAT's "file:line " prefix dropped (the
   --  runtime raises Go-worded messages itself, e.g. "index out of
   --  range [5] with length 3"), else E's exception name. A message
   --  already in Go's "interface conversion: ..." form (a failed type
   --  assertion, which Go does not prefix) is returned unchanged, as
   --  is one of the plain texts below.
   function Runtime_Error_Text
     (E : Ada.Exceptions.Exception_Occurrence) return String;

   --  Go's run-time panics whose text has no "runtime error: " prefix
   --  (Go's plainError): the channel package raises them with exactly
   --  this message, and Runtime_Error_Text returns it unchanged.
   Send_On_Closed  : constant String := "send on closed channel";
   Close_Of_Closed : constant String := "close of closed channel";
   Close_Of_Nil    : constant String := "close of nil channel";

   --  Test seam: the procedure Finish calls last. The default (null)
   --  is GNAT.OS_Lib.OS_Exit; AUnit installs one that records the code
   --  and raises, since a real exit would end the test runner.
   type Exit_Handler is access procedure (Code : Integer);
   procedure Set_Exit_Handler (H : Exit_Handler);

end Gada.Core.Process;
