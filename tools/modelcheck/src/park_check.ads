--  Model-check harness for Gada.Async.Park_Word.
--
--  One goroutine parks once. Its worker, in the same thread, finishes
--  the switch and commits. Two other threads each call Unpark. The
--  goroutine must be queued exactly once if it parked and not at all
--  if it did not, and never before its context was saved.
with Interfaces.C;

package Park_Check is
   function Main return Interfaces.C.int
     with Export, Convention => C, External_Name => "main";
end Park_Check;
