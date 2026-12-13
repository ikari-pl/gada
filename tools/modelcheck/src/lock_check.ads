--  Model-check harness for Gada.Async.Locks.
--
--  Three threads each take the lock, add one to a plain variable and
--  release. GenMC reports a race if two can be inside at once, a
--  thread left asleep for ever if a wake-up can be lost, and the
--  final check catches a lost update.
with Interfaces.C;

package Lock_Check is
   function Main return Interfaces.C.int
     with Export, Convention => C, External_Name => "main";
end Lock_Check;
