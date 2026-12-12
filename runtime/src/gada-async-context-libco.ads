--  Gada.Async.Context.Libco — thin C bindings to vendored libco.
--
--  Private child of Gada.Async.Context: external `with`-ing is rejected
--  at compile time, mirroring the Gada.Core.Memory.Libgc pattern from
--  Phase 2. Higher layers reach for libco only via Gada.Async.Context
--  (and, later, Gada.Async.Scheduler), keeping the layering contract
--  from docs/adr/0002-runtime-layered.md intact.
--
--  Bindings are pragma Imports — no body. The C symbols resolve at link
--  time from runtime/src/vendor/libco/{amd64,aarch64}.c (the per-arch
--  source the gpr selects via the ARCH scenario variable per
--  docs/adr/0007-libco-vendoring.md §5).
--
--  Threads: we build libco with LIBCO_MP, which makes its record of
--  the active cothread per OS thread. A cothread's saved state holds
--  nothing tied to the thread that saved it, so a cothread that has
--  switched away may be resumed from another thread (ADR-0014, item
--  1). An earlier version of this comment said it could not.

with Interfaces.C;
with System;

private package Gada.Async.Context.Libco is

   --  libco's `cothread_t` is `typedef void* cothread_t;` — exposing
   --  it here as System.Address keeps the C-side signatures honest.
   --  The public Context type is a private derivation of
   --  System.Address (see Gada.Async.Context's private part), so
   --  conversions inside the Gada.Async.Context body don't need an
   --  unchecked cast.

   subtype Cothread is System.Address;

   Null_Cothread : constant Cothread := System.Null_Address;

   --  Function-pointer type matching libco's `void (*)(void)` entry
   --  point. The `with Convention => C` is load-bearing: an Ada
   --  `access procedure` without it would have a different ABI on
   --  some targets (extra hidden context parameter for nested
   --  procedures), and libco would call it with stale registers.
   type C_Entry is access procedure with Convention => C;

   --  The active cothread for the calling OS thread. The "main"
   --  cothread (the one the OS thread starts on) is materialised
   --  lazily by libco on first call; there is no need for an
   --  explicit Make for it.
   function Co_Active return Cothread;
   pragma Import (C, Co_Active, "co_active");

   --  Build a cothread in caller-supplied memory [Memory, Memory +
   --  Stack_Size). The entry point runs *only* when the cothread is
   --  first switched to. Returns Memory itself as the handle (co_derive
   --  puts its register save area at the low end, amd64.c / aarch64.c).
   --  The caller owns the memory and frees it itself; libco's own
   --  co_create / co_delete (plain malloc / free) are not bound, because
   --  the collector must know every goroutine stack: Gada.Async.Context
   --  takes its stacks from Gada.Core.Memory.Stacks.
   function Co_Derive
     (Memory      : System.Address;
      Stack_Size  : Interfaces.C.unsigned;
      Entry_Point : C_Entry) return Cothread;
   pragma Import (C, Co_Derive, "co_derive");

   --  Suspend the caller and resume Target. Returns when some other
   --  cothread switches back to the caller. Called only through
   --  Gada.Core.Memory.Stacks.Switch, which keeps the collector's view
   --  of the running stack in step. If Target's entry
   --  procedure has already returned, behaviour is undefined — the
   --  Phase 3 scheduler is responsible for never reaching that state.
   procedure Co_Switch (Target : Cothread);
   pragma Import (C, Co_Switch, "co_switch");

end Gada.Async.Context.Libco;
