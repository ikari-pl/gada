--  Gada.Core.Panic — Go-style `panic` / `recover`.
--
--  Go's contract:
--    - `panic(v)` halts normal execution, then unwinds the stack
--      running deferred calls along the way. If no deferred call
--      recovers, the program terminates with a stack trace.
--    - `recover()` is meaningful only inside a deferred call. If
--      a panic is in flight, `recover` returns the panic value
--      and stops the unwind — the panicking function returns
--      normally (i.e. its caller sees a normal return). Outside
--      a deferred call, or with no panic in flight, `recover`
--      returns `nil`.
--
--  This package provides the data-plane half of that contract:
--  the panic-payload stack and the runtime entry points.
--
--  The control-plane half — converting "we recovered" into "the
--  function returns normally" — is the *compiler-emit* layer's
--  job (Phase 2 item 8). Each transpiled Go function is wrapped
--  with a catch-all that re-raises only if Recover was *not*
--  called inside a deferred call. The runtime side exposes
--  `Is_Panicking` so the wrapper can make that decision.
--
--  Generic over Payload_Type so the per-program "panic value
--  type" stays statically typed. A Go program panics with an
--  `any` value; the compiler-emit layer instantiates this generic
--  once per program over Gada.Std.Any_Values.Any_Value (Go's `any`),
--  whose Image renders the value the way Go's panic report does.
--
--  ## Go's rules this package enforces with the emitted code
--
--  * recover() stops a panic only when it is called *directly* by a
--    deferred function that runs *because of* that panic. Each
--    emitted function snapshots Depth on entry (its "base"); its
--    deferred-call closures call Arm_Recover (Base) just before the
--    deferred function, which arms a one-shot token iff a panic newer
--    than the frame's base is in flight. A function that calls
--    recover() takes the token first thing (Take_Recover_Token) and
--    passes it to every Recover (Token): only the deferred function
--    itself ever holds it, never a helper it calls, a call deferred by
--    a frame that returns normally, or a non-deferred call.
--  * A panic raised inside a deferred call replaces the one in flight
--    (Go marks that one aborted) and keeps unwinding, so later
--    deferred calls can recover it (Deferred_Raise, Settle).
--  * A runtime error (an Ada Constraint_Error from a failed check, or
--    Gada.Async.Channels.Channel_Closed from a send on / close of a
--    closed channel) is a Go panic too: Capture turns it into one whose value is
--    From_Runtime_Error (its Go error text), so recover() stops it.
--    Every other Ada exception (Storage_Error, Program_Error, ...) is
--    not a Go panic and is never stopped by recover().
--
--  Per docs/adr/0006-runtime-performance-bar.md: zero-alloc on
--  the panic and recover paths (the pending-stack is a fixed
--  bounded array; v1 single-threaded runtime, one global stack;
--  Phase 3 promotes this to a per-task TLS slot when goroutines
--  arrive).

with Ada.Exceptions;

generic
   type Payload_Type is private;
   Default : Payload_Type;
   --  Go's rendering of a panic value in the "panic: ..." report.
   with function Image (Value : Payload_Type) return String;
   --  The panic value of a runtime error whose Go error text is Text
   --  ("runtime error: integer divide by zero").
   with function From_Runtime_Error (Text : String) return Payload_Type;
package Gada.Core.Panic is

   --  The Ada exception we raise. Compiler-emit's per-function
   --  wrapper catches this name.
   Panicking : exception;

   --  Push Value onto the panic stack and raise Panicking, with
   --  Image (Value) as the exception message. Never returns; the
   --  `with No_Return` aspect tells GNAT (and the caller) the
   --  control-flow guarantee.
   procedure Do_Panic (Value : Payload_Type)
     with No_Return;

   --  Unchecked inspect-and-pop of the top panic payload, for runtime
   --  code and tests that do not go through emitted Go functions:
   --  the most recent pending value (its frame cleared), or Default
   --  when no panic is in flight. Emitted Go code uses the checked
   --  Recover (Token) below instead.
   function Recover return Payload_Type;

   --  True iff a Do_Panic call has not yet been balanced by a
   --  Recover.
   function Is_Panicking return Boolean;

   --  Number of panics in flight on the calling goroutine.
   function Depth return Natural;

   ---------------------------------------------------------------
   --  Go's direct-deferred-call rule for recover().
   ---------------------------------------------------------------

   --  Called by a deferred-call closure of a frame whose entry Depth
   --  was Base, just before it calls a deferred function that calls
   --  recover() directly: arm the token iff a panic newer than Base
   --  is in flight (the deferred call runs because of it).
   procedure Arm_Recover (Base : Natural);

   --  Called by the same closure once the deferred function returns,
   --  or after Deferred_Raise when it raised: drop an unused token and
   --  the record of what this call recovered (an enclosing armed call's
   --  record stays: a deferred function that recovered and then calls a
   --  function whose deferred calls run keeps its record for the
   --  report chain of a later panic).
   procedure Disarm_Recover;

   --  First thing a function that calls recover() does: take the
   --  armed token (0 when not armed) and clear it, so no function it
   --  calls can see it.
   function Take_Recover_Token return Natural;

   --  Go's recover(): the in-flight panic's value, popped, iff Token
   --  is armed and that panic is still the one it was armed for (a
   --  second recover() in the same deferred call yields Default);
   --  Default otherwise.
   function Recover (Token : Natural) return Payload_Type;

   ---------------------------------------------------------------
   --  Frames: runtime errors, panics in deferred calls, frame exit.
   ---------------------------------------------------------------

   --  True iff E is a Go panic: Panicking or a runtime error
   --  (Constraint_Error, Gada.Async.Channels.Channel_Closed).
   function Is_Go_Panic
     (E : Ada.Exceptions.Exception_Occurrence) return Boolean;

   --  A runtime error E (see Is_Go_Panic) becomes a pending panic
   --  whose value is From_Runtime_Error (its Go text); any other
   --  exception is left alone (a Panicking occurrence already has its
   --  value pending), except a Go fatal error (Storage_Error: a stack
   --  overflow), which ends the program at once through
   --  Gada.Core.Process.Fatal, before any deferred call runs. Called
   --  once per occurrence, by the innermost frame with deferred
   --  calls, before they run.
   procedure Capture (E : Ada.Exceptions.Exception_Occurrence);

   --  A deferred call of the frame whose entry Depth was Base ended
   --  with E. If E is a Go panic, Capture it, collapse the frame's
   --  pending panics to the newest one (Go aborts the panic the
   --  deferred call ran for; its image joins the report chain) and set
   --  Panicked; any other exception leaves the state alone.
   procedure Deferred_Raise
     (E        : Ada.Exceptions.Exception_Occurrence;
      Base     : Natural;
      Panicked : in out Boolean);

   --  The exit decision of a frame whose entry Depth was Base, after
   --  its deferred calls ran, with E the occurrence that reached its
   --  handler (Program_Error when a deferred call raised; Panicked
   --  tells that apart from a genuine one): a panic newer than Base is
   --  still in flight -> Propagate it; else, when E was a Go panic,
   --  return (a deferred call recovered it: the function returns
   --  normally); else re-raise E.
   procedure Settle
     (E        : Ada.Exceptions.Exception_Occurrence;
      Base     : Natural;
      Panicked : Boolean);

   --  Raise Panicking for the newest pending panic.
   procedure Propagate
     with No_Return;

   --  Go's report text for the newest pending panic: the panics it
   --  aborted or followed, then its own Image ("" when none).
   function Message return String;

   --  Settle for main, whose handler ends the process instead of
   --  propagating: an unrecovered panic -> Gada.Core.Process.
   --  Unhandled_Panic (Message, E); a recovered Go panic -> return
   --  (main returns normally); anything else ->
   --  Gada.Core.Process.Unhandled (E).
   procedure Main_Exit
     (E        : Ada.Exceptions.Exception_Occurrence;
      Base     : Natural;
      Panicked : Boolean);

   --  The scheduler's Unhandled_Handler for this instance
   --  (Gada.Async.Scheduler.Set_Unhandled_Handler): E escaped a
   --  goroutine's body, whose frames have all run their deferred
   --  calls. Go ends the program as for main: Capture (E) (a runtime
   --  error that crossed no frame with deferred calls is still raw),
   --  then Main_Exit (E, 0, False) reports the panic pending on the
   --  goroutine, with its report chain, and exits 2.
   procedure Goroutine_Exit (E : Ada.Exceptions.Exception_Occurrence);

end Gada.Core.Panic;
