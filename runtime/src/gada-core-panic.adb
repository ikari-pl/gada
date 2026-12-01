--  Gada.Core.Panic body — see spec for design.
--
--  ## Per-goroutine pending-panic state (Phase 3 promotion)
--
--  The pending-panic stack used to be a single package-body global
--  (one fixed array + one Natural). That was correct for the v1
--  single-threaded runtime, but Phase 3's scheduler is M:N: several
--  goroutines share one worker (one OS thread), and a single global —
--  or even a `pragma Thread_Local_Storage` slot — would let one
--  goroutine observe or overwrite another's panic state. TLS
--  partitions by *OS thread*; panic state must partition by
--  *goroutine*. (See roadmap/03-concurrency.md, "Promote Gada.Core.
--  Panic Pending stack to per-goroutine storage".)
--
--  The state now lives in a heap-allocated Panic_State_Type per
--  goroutine, reached through the scheduler's opaque per-goroutine
--  slot (`Gada.Async.Scheduler.Get_Local_Storage` /
--  `Set_Local_Storage`). The slot is a bare `System.Address` so the
--  scheduler — which sits at a layer this generic must not force its
--  Payload_Type onto — never names Panic_State_Type. We register a
--  finalizer with Set_Local_Storage; the scheduler runs it when the
--  goroutine is reaped, reclaiming the block. First Do_Panic on a
--  goroutine allocates the block; a goroutine that never panics never
--  allocates (Recover / Is_Panicking only *read* the slot).
--
--  ## Main-task fallback
--
--  The non-goroutine context (the main Ada task before any Spawn, the
--  test harness's own task) has no Goroutine_Record. There,
--  Get/Set_Local_Storage route to a single `Main_Local_Storage`
--  global inside the scheduler — genuinely single-threaded, so a
--  plain global is correct. That fallback is what keeps panic /
--  recover working (and the v1 single-threaded panic_suite passing)
--  with no goroutine in sight. Main-context state is never reaped, so
--  its one block leaks at program exit; the OS reclaims it.
--
--  Zero-alloc on the *steady-state* panic/recover path still holds
--  for the stack itself (the array is fixed, Do_Panic does no
--  allocation once the block exists); the one-time per-goroutine
--  block and the report-chain prefix of a panic raised in a deferred
--  call are the only allocations. The pending stack starts with room
--  for 16 nested panics and doubles when a deeper chain needs more:
--  Go has no limit, and a fixed cap would turn the overflow into a
--  runtime error that a deferred recover() would then silently stop.
--
--  ## Report chain
--
--  Each pending entry carries the text Go prints *before* its value
--  when it ends the program: the panics it aborted ("10" & LF & HT &
--  "panic: ") or followed after their recovery ("10 [recovered]" & LF
--  & HT & "panic: "). Deferred_Raise builds it when a deferred call
--  panics; Message renders it.

with System;
with System.Address_To_Access_Conversions;
with Ada.Characters.Latin_1;
with Ada.Strings.Unbounded;
with Ada.Unchecked_Deallocation;
with Gada.Async.Channels;
with Gada.Async.Scheduler;
with Gada.Core.Process;

use type System.Address;
use type Ada.Strings.Unbounded.Unbounded_String;

package body Gada.Core.Panic is

   use type Ada.Exceptions.Exception_Id;

   package UB renames Ada.Strings.Unbounded;

   --  Initial room of the pending stack: more nested panics than a
   --  sane Go program produces, so growing (Push) is rare.
   Initial_Pending : constant := 16;

   --  The separator Go prints between the panics of a chain.
   Chain_Sep : constant String :=
     Ada.Characters.Latin_1.LF & Ada.Characters.Latin_1.HT & "panic: ";

   type Pending_Entry is record
      Value  : Payload_Type := Default;
      Prefix : UB.Unbounded_String;  -- report chain before Value
   end record;

   --  Per-goroutine (or per-main-task) panic state. Heap-allocated on
   --  first use, hung off the scheduler's opaque slot, reclaimed by
   --  Finalize_State when the owning goroutine is reaped.
   type Pending_Array is array (Positive range <>) of Pending_Entry;
   type Pending_Access is access Pending_Array;

   procedure Free_Pending is
     new Ada.Unchecked_Deallocation (Pending_Array, Pending_Access);

   type Panic_State_Type is record
      Pending       : Pending_Access :=
        new Pending_Array (1 .. Initial_Pending);
      Pending_Count : Natural := 0;
      --  Go's direct-deferred-call rule: the Depth Arm_Recover armed
      --  the token for (0 = not armed).
      Token         : Natural := 0;
      --  What the current deferred call recovered, for the report
      --  chain if it then panics: the entry's report text and the
      --  Depth it was popped from (0 = nothing).
      Recovered      : UB.Unbounded_String;
      Recovered_From : Natural := 0;
      --  Deferred calls armed and not yet disarmed (nesting: a deferred
      --  call can call a function whose own deferred calls run), and
      --  the level whose call recorded Recovered: a nested call's
      --  Disarm_Recover must not drop an outer call's record.
      Arm_Level       : Natural := 0;
      Recovered_Level : Natural := 0;
   end record;

   package State_Conv is
     new System.Address_To_Access_Conversions (Panic_State_Type);
   subtype State_Access is State_Conv.Object_Pointer;
   use type State_Conv.Object_Pointer;

   procedure Free_State is
     new Ada.Unchecked_Deallocation
       (Object => Panic_State_Type, Name => State_Conv.Object_Pointer);

   --  Reclaimer handed to the scheduler. Runs once, on reap, against
   --  the goroutine's slot address. Called as an ordinary Ada access-
   --  to-procedure (no C convention needed).
   procedure Finalize_State (Addr : System.Address);
   procedure Finalize_State (Addr : System.Address) is
      S : State_Access := State_Conv.To_Pointer (Addr);
   begin
      --  A goroutine reaped mid-panic (its unhandled handler returned)
      --  no longer unwinds one.
      if S.Pending_Count > 0 then
         Gada.Core.Process.Panic_Ends;
      end if;
      Free_Pending (S.Pending);
      Free_State (S);
   end Finalize_State;   --  lcov terminator, excluded (COVERAGE.md)

   --  Read the current context's state without allocating. Returns
   --  null when no panic has ever happened here — Recover and
   --  Is_Panicking use this so a non-panicking context stays
   --  allocation-free.
   function Peek_State return State_Access is
     (State_Conv.To_Pointer (Gada.Async.Scheduler.Get_Local_Storage));

   --  Read-or-create the current context's state. Allocates and
   --  registers the block on first use.
   function Get_State return State_Access;
   function Get_State return State_Access is
      Addr : constant System.Address :=
        Gada.Async.Scheduler.Get_Local_Storage;
   begin
      if Addr /= System.Null_Address then
         return State_Conv.To_Pointer (Addr);
      end if;
      return S : constant State_Access := new Panic_State_Type do
         Gada.Async.Scheduler.Set_Local_Storage
           (Addr      => State_Conv.To_Address (S),
            Finalizer => Finalize_State'Unrestricted_Access);
         --  'Unrestricted_Access (GNAT) bypasses RM 3.10.2(32): the
         --  named Storage_Finalizer access type lives at library level
         --  in the scheduler, while Finalize_State lives in this
         --  generic body. The instantiation is itself library-level
         --  (one per program), so the stored access never dangles —
         --  same idiom the scheduler's Spawn path uses for closures.
      end return;
   end Get_State;

   --  Push Value as the newest pending panic.
   procedure Push (Value : Payload_Type);
   procedure Push (Value : Payload_Type) is
      S   : constant State_Access := Get_State;
      Old : Pending_Access;
   begin
      --  Full: double the room. Go has no nesting limit. Old lives at
      --  procedure level rather than in a declare block: one block
      --  terminator fewer for lcov to report (COVERAGE.md).
      if S.Pending_Count = S.Pending'Last then
         Old := S.Pending;
         S.Pending := new Pending_Array (1 .. 2 * Old'Last);
         S.Pending (Old'Range) := Old.all;
         Free_Pending (Old);
      end if;
      S.Pending_Count := @ + 1;
      S.Pending (S.Pending_Count) := (Value => Value, Prefix => <>);
      if S.Pending_Count = 1 then
         Gada.Core.Process.Panic_Begins;  -- Go's runningPanicDefers
      end if;
   end Push;   --  lcov terminator, excluded (COVERAGE.md)

   --  Pop the newest pending panic of S (Pending_Count > 0).
   function Pop (S : State_Access) return Payload_Type;
   function Pop (S : State_Access) return Payload_Type is
   begin
      return V : constant Payload_Type := S.Pending (S.Pending_Count).Value
      do
         S.Pending (S.Pending_Count) := (others => <>);  -- drop refs
         S.Pending_Count := @ - 1;
         if S.Pending_Count = 0 then
            Gada.Core.Process.Panic_Ends;  -- recovered
         end if;
      end return;
   end Pop;

   procedure Do_Panic (Value : Payload_Type) is
   begin
      Push (Value);
      --  The message carries the value's image so the Ada occurrence
      --  names the panic too; the report itself comes from Message.
      raise Panicking with Image (Value);
   end Do_Panic;

   function Recover return Payload_Type is
      S : constant State_Access := Peek_State;
   begin
      if S = null or else S.Pending_Count = 0 then
         return Default;
      end if;
      return Pop (S);
   end Recover;

   function Is_Panicking return Boolean is (Depth > 0);

   function Depth return Natural is
      S : constant State_Access := Peek_State;
   begin
      return (if S = null then 0 else S.Pending_Count);
   end Depth;

   procedure Arm_Recover (Base : Natural) is
      S : constant State_Access := Peek_State;
   begin
      --  No state means no panic was ever raised here: nothing to arm.
      if S /= null then
         S.Token := (if S.Pending_Count > Base then S.Pending_Count else 0);
         S.Arm_Level := @ + 1;
      end if;
   end Arm_Recover;

   procedure Disarm_Recover is
      S : constant State_Access := Peek_State;
   begin
      if S /= null then
         S.Token := 0;
         if S.Recovered_Level >= S.Arm_Level then
            S.Recovered_From := 0;
            S.Recovered := UB.Null_Unbounded_String;
         end if;
         --  No state at Arm_Recover time means no level was opened:
         --  every enclosing arm saw no state either.
         if S.Arm_Level > 0 then
            S.Arm_Level := @ - 1;
         end if;
      end if;
   end Disarm_Recover;

   function Take_Recover_Token return Natural is
      S : constant State_Access := Peek_State;
   begin
      if S = null then
         return 0;
      end if;
      return T : constant Natural := S.Token do
         S.Token := 0;
      end return;
   end Take_Recover_Token;

   function Recover (Token : Natural) return Payload_Type is
      S : constant State_Access := Peek_State;
   begin
      if Token = 0 or else S = null or else S.Pending_Count /= Token then
         return Default;
      end if;
      S.Recovered :=
        S.Pending (Token).Prefix & Image (S.Pending (Token).Value);
      S.Recovered_From := Token;
      S.Recovered_Level := S.Arm_Level;
      return Pop (S);
   end Recover;

   --  A Go run-time panic raised by Ada code: a failed language check
   --  (Constraint_Error) or a closed-channel operation.
   function Is_Runtime_Error
     (E : Ada.Exceptions.Exception_Occurrence) return Boolean
   is
      Id : constant Ada.Exceptions.Exception_Id :=
        Ada.Exceptions.Exception_Identity (E);
   begin
      return Id = Constraint_Error'Identity
        or else Id = Gada.Async.Channels.Channel_Closed'Identity;
   end Is_Runtime_Error;

   function Is_Go_Panic
     (E : Ada.Exceptions.Exception_Occurrence) return Boolean
   is
      Id : constant Ada.Exceptions.Exception_Id :=
        Ada.Exceptions.Exception_Identity (E);
   begin
      return Id = Panicking'Identity or else Is_Runtime_Error (E);
   end Is_Go_Panic;

   procedure Capture (E : Ada.Exceptions.Exception_Occurrence) is
   begin
      if Gada.Core.Process.Is_Fatal (E) then
         --  Go's fatal error: the program ends before any deferred
         --  call runs (returns only under a test exit handler).
         Gada.Core.Process.Fatal (E);
      elsif Is_Runtime_Error (E) then
         Push (From_Runtime_Error (Gada.Core.Process.Runtime_Error_Text (E)));
      end if;
   end Capture;

   procedure Deferred_Raise
     (E        : Ada.Exceptions.Exception_Occurrence;
      Base     : Natural;
      Panicked : in out Boolean)
   is
      S     : State_Access;
      Chain : UB.Unbounded_String;
   begin
      if not Is_Go_Panic (E) then
         return;
      end if;
      Capture (E);
      S := Peek_State;
      if S = null or else S.Pending_Count <= Base then
         --  A Go panic with nothing pending for this frame cannot
         --  happen; leave E to surface as what it is.
         return;
      end if;
      --  The newest panic aborts every older one of this frame (Go
      --  prints them first) and follows the panic the deferred call
      --  recovered, if any.
      for I in Base + 1 .. S.Pending_Count - 1 loop
         Chain := @ & S.Pending (I).Prefix & Image (S.Pending (I).Value)
           & Chain_Sep;
      end loop;
      if S.Recovered_From > Base then
         Chain := @ & S.Recovered & " [recovered]" & Chain_Sep;
      end if;
      S.Recovered_From := 0;
      S.Recovered := UB.Null_Unbounded_String;
      S.Pending (Base + 1) :=
        (Value  => S.Pending (S.Pending_Count).Value,
         Prefix => Chain & S.Pending (S.Pending_Count).Prefix);
      for I in Base + 2 .. S.Pending_Count loop
         S.Pending (I) := (others => <>);
      end loop;
      S.Pending_Count := Base + 1;
      Panicked := True;
   end Deferred_Raise;

   --  True iff E, reaching a frame's handler, came from a Go panic:
   --  a Go panic itself, or the Program_Error Ada raises after a
   --  deferred call of the frame panicked (Panicked).
   function Frame_Panic
     (E : Ada.Exceptions.Exception_Occurrence; Panicked : Boolean)
      return Boolean
   is (Is_Go_Panic (E)
       or else (Panicked
                and then Ada.Exceptions.Exception_Identity (E)
                         = Program_Error'Identity));

   procedure Settle
     (E        : Ada.Exceptions.Exception_Occurrence;
      Base     : Natural;
      Panicked : Boolean) is
   begin
      if Depth > Base then
         Propagate;
      elsif not Frame_Panic (E, Panicked) then
         Ada.Exceptions.Reraise_Occurrence (E);
      end if;
   end Settle;

   procedure Propagate is
      S : constant State_Access := Get_State;
   begin
      raise Panicking with Image (S.Pending (S.Pending_Count).Value);
   end Propagate;

   function Message return String is
      S : constant State_Access := Peek_State;
   begin
      if S = null or else S.Pending_Count = 0 then
         return "";
      end if;
      return UB.To_String (S.Pending (S.Pending_Count).Prefix)
        & Image (S.Pending (S.Pending_Count).Value);
   end Message;

   procedure Main_Exit
     (E        : Ada.Exceptions.Exception_Occurrence;
      Base     : Natural;
      Panicked : Boolean) is
   begin
      if Depth > Base then
         Gada.Core.Process.Unhandled_Panic (Message, E);
      elsif not Frame_Panic (E, Panicked) then
         Gada.Core.Process.Unhandled (E);
      end if;
   end Main_Exit;

   procedure Goroutine_Exit (E : Ada.Exceptions.Exception_Occurrence) is
   begin
      --  Every frame with deferred calls turns a runtime error into a
      --  pending panic and re-raises Panicking, so a Constraint_Error
      --  that reaches here crossed none: nothing captured it yet, and
      --  Main_Exit (Depth 0) would take it for a recovered one.
      Capture (E);
      Main_Exit (E, 0, False);
   end Goroutine_Exit;

end Gada.Core.Panic;
