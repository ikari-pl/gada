--  Model-check harness for Gada.Async.Run_Ring.
--
--  One owner puts Items items into a ring of Capacity slots and takes
--  one back; each of Thieves threads grabs once into a ring of its
--  own. When all have finished, every item must have been taken
--  exactly once, by somebody.
with Interfaces.C;

package Ring_Check is
   function Main return Interfaces.C.int
     with Export, Convention => C, External_Name => "main";
end Ring_Check;
