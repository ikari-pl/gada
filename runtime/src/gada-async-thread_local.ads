--  Gada.Async.Thread_Local
--
--  One address-sized slot per OS thread, read and written through
--  calls the compiler cannot see through.
--
--  Why not a plain `pragma Thread_Local_Storage` variable: code that
--  runs on a coroutine can be parked on one thread and resumed on
--  another (ADR-0014, item 1). At -O2 GCC works out the address of a
--  thread-local variable once per function and keeps it in a
--  register, so after such a move the code would go on reading the
--  slot of the thread it left. Marking an accessor No_Inline is not
--  enough: GCC proves that a function which only reads a thread-local
--  has no side effects and removes a second call to it.
--
--  Get and Set are therefore No_Inline and contain an empty volatile
--  assembler statement, which GCC must assume does anything. Every
--  call works the address out again on the thread it runs on. (QEMU
--  uses the same construction, in include/qemu/coroutine-tls.h.)
--
--  Rule for callers: never keep the result of Get across a point
--  where the coroutine may be parked. Call Get again.
--
--  The slot is not scanned by the collector. Store only addresses
--  that something else keeps alive.

with System;

package Gada.Async.Thread_Local is

   --  The calling thread's slot; Null_Address until that thread
   --  calls Set.
   function Get return System.Address with No_Inline;

   procedure Set (Value : System.Address) with No_Inline;

end Gada.Async.Thread_Local;
