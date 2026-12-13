--  Model-check harness for Gada.Async.Idle.
--
--  A producer queues one item per worker, calling Wake_One after
--  each, as a busy worker does when it pushes to its ring. Each
--  worker follows the loop given in the spec of Gada.Async.Idle until
--  it has taken one item, and then ends: it stands for a worker that
--  runs that goroutine from then on. The queue is a pair of counters
--  with the orderings of Gada.Async.Run_Ring, so that the barriers in
--  Idle are needed here exactly where the scheduler needs them.
--
--  Property: every worker ends. If an item can be left queued while
--  the workers still without one sleep and nobody is due to wake
--  them, such a worker sleeps for ever, and GenMC (run with
--  -check-liveness) reports it.
--
--  Workers is 1. That shows the race the barriers in Idle exist for:
--  the thread that queues work against the worker that goes to
--  sleep. With two workers the searcher count and the chain of
--  wake-ups would be exercised as well, but GenMC 0.20.0 does not
--  finish that exploration (not in 400 s on ten threads, even under
--  sequential consistency), so those rules rest on the unit and
--  stress tests; see README.md, "What is not checked".
with Interfaces.C;

package Idle_Check is
   function Main return Interfaces.C.int
     with Export, Convention => C, External_Name => "main";
end Idle_Check;
