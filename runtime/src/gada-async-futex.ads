--  Gada.Async.Futex
--
--  Sleep until a 32-bit word changes, and wake whoever sleeps on one.
--  The kernel does the comparison and the sleep in one step, so a
--  wake-up that comes between a caller's own check of the word and
--  its Wait is not lost. See gada_async_futex.c for what each
--  platform provides.
--
--  The model checker replaces this package's body with one it can
--  follow (tools/modelcheck/src/model); the spec is shared.

with Interfaces; use Interfaces;
with System;

package Gada.Async.Futex with Preelaborate is

   Forever : constant Integer_64 := -1;

   --  Sleep while the word at Word equals Expected, for at most
   --  Timeout_Ns nanoseconds (Forever: no limit). May return early
   --  for no reason: read the word again and decide.
   procedure Wait
     (Word       : System.Address;
      Expected   : Unsigned_32;
      Timeout_Ns : Integer_64);

   --  Wake one thread that sleeps on Word, or every one. Change the
   --  word first.
   procedure Wake_One (Word : System.Address);
   procedure Wake_All (Word : System.Address);

end Gada.Async.Futex;
