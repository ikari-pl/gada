--  Gada.Async.Context body — trampoline pattern.
--
--  libco's entry is a parameterless C function pointer with no way to
--  pass per-cothread state. Make therefore stores the user's entry in the
--  coroutine's stack header (Gada.Core.Memory.Stacks), and a static
--  C-convention trampoline calls co_active() to find its own header and
--  dispatches. The header also records who first switched in, which is
--  where the trampoline goes when the entry returns.
--
--  Cothreads cannot be switched between OS threads (see
--  Gada.Async.Context.Libco); a header is written by Make before the
--  cothread is handed to the thread that runs it.

with Ada.Exceptions;
with Ada.Text_IO;
with Ada.Unchecked_Conversion;
with Interfaces.C;
with System.Storage_Elements;

with Gada.Core.Memory;
with Gada.Core.Memory.Stacks;
with Gada.Async.Context.Libco;

package body Gada.Async.Context is

   --  Hash an Address by treating it as an unsigned integer. libco's
   --  cothread allocations are page-aligned; using the raw bits is
   --  fine for the load factors we care about (entry-table size <=
   --  number of live goroutines, which is bounded by the scheduler).
   function To_Address is new Ada.Unchecked_Conversion
     (Source => Entry_Procedure, Target => System.Address);
   function To_Entry is new Ada.Unchecked_Conversion
     (Source => System.Address, Target => Entry_Procedure);

   --  C-convention trampoline. libco invokes this with no arguments;
   --  we rediscover ourselves via co_active() and dispatch to the
   --  user's entry. Marked No_Return because every control-flow path
   --  through the body terminates in an unconditional Co_Switch loop —
   --  control never falls off the end into libco's undefined-behaviour
   --  territory. (This also drops the implicit-return basic block that
   --  gcov would otherwise instrument at "end Trampoline;".)
   procedure Trampoline with Convention => C, No_Return;

   --  Every switch goes through the collector-aware switch (see
   --  Gada.Core.Memory.Stacks and the "Collector roots" section of
   --  ADR-0013): it records where the left stack stopped.
   procedure Switch (Target : System.Address);

   procedure Switch (Target : System.Address) is
   begin
      Gada.Core.Memory.Stacks.Switch
        (From      => Libco.Co_Active,
         To        => Target,
         Do_Switch => Libco.Co_Switch'Access);
   end Switch;

   procedure Trampoline is
      Self : System.Address;
      Ep   : Entry_Procedure;
   begin
      --  First, before anything can allocate: make this stack's own
      --  secondary stack current.
      Self := Libco.Co_Active;
      Gada.Core.Memory.Stacks.Entered (Self);
      Ep := To_Entry (Gada.Core.Memory.Stacks.Entry_Of (Self));
      if Ep /= null then
         --  Convention => C subprograms must NOT propagate Ada
         --  exceptions across the C ABI boundary — libco invokes us via
         --  a `void(*)(void)` C function pointer, and the Itanium /
         --  AArch64 unwinders can't safely cross that frame. Catch
         --  everything the user's entry can raise, log to stderr (the
         --  conventional Ada diagnostic channel for runtime-internal
         --  faults), and fall through to the tail-loop which yields
         --  control back to the spawner. Swallowing here is the lesser
         --  evil vs UB; the Phase 3 scheduler's Goroutine_Trampoline
         --  will install its own State => DONE handler so panics
         --  surface as the right thing one layer up.
         --  (PR #3 review feedback, gemini-code-assist.)
         begin
            Ep.all;
         exception
            when E : others =>
               Ada.Text_IO.Put_Line
                 (Ada.Text_IO.Standard_Error,
                  "Gada.Async.Context.Trampoline: unhandled "
                  & "exception from cothread entry: "
                  & Ada.Exceptions.Exception_Information (E));
         end;
      end if;
      --  Ep returned. Yield back to the cothread that switched into us
      --  on first entry; the switch that entered it recorded that cothread.
      loop
         Switch (Gada.Core.Memory.Stacks.Exit_Of (Self));
      end loop;
   end Trampoline;

   procedure Make
     (C           : out Context;
      Entry_Point : Entry_Procedure;
      Stack_Size  : Positive := 64 * 1024)
   is
      Stack  : System.Address;
      New_Co : Libco.Cothread;
   begin
      --  The stack is registered with the collector (scanned while
      --  parked), which needs the collector initialised and thread
      --  registration enabled; Initialize runs that once per process.
      Gada.Core.Memory.Initialize;
      Stack := Gada.Core.Memory.Stacks.Allocate
        (System.Storage_Elements.Storage_Count (Stack_Size));
      if System."=" (Stack, System.Null_Address) then
         --  malloc returned NULL (out of address space for the stack,
         --  primarily). Surface as a Storage_Error so callers can choose
         --  to recover; the Phase 3 scheduler will catch this and report
         --  goroutine-spawn failure rather than crash.
         --
         --  LCOV_EXCL_START — defensive OOM path. malloc does not
         --  deterministically return NULL across the CI fleet
         --  (overcommit on Linux, large-VA on macOS arm64), so there is
         --  no portable test that exercises this branch. The raise is
         --  one statement guarded by a deterministic equality test
         --  against Null_Address; the Phase 3 scheduler will gain
         --  fault-injection support that re-covers it.
         raise Storage_Error
           with "Gada.Async.Context.Make: out of memory for the stack";
         --  LCOV_EXCL_STOP
      end if;
      --  co_derive returns Stack itself as the handle, which is how
      --  Gada.Core.Memory.Stacks.Switch recognises the stack.
      New_Co := Libco.Co_Derive
        (Memory      => Stack,
         Stack_Size  => Interfaces.C.unsigned (Stack_Size),
         Entry_Point => Trampoline'Access);
      Gada.Core.Memory.Stacks.Set_Entry (Stack, To_Address (Entry_Point));
      C := Context (New_Co);
   end Make;

   function Active return Context is
   begin
      return Context (Libco.Co_Active);
   end Active;

   procedure Switch_To (Target : Context) is
      Tgt : constant System.Address := System.Address (Target);
   begin
      --  The switch also records the first cothread that enters Target,
      --  where the trampoline goes once the entry returns.
      Switch (Tgt);
   end Switch_To;

   procedure Free (C : in out Context) is
   begin
      if C = Null_Context then
         return;
      end if;
      Gada.Core.Memory.Stacks.Free (System.Address (C));
      C := Null_Context;
   end Free;

end Gada.Async.Context;
