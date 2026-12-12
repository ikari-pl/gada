--  Prestart_Suite — what happens before anything starts the collector.
--
--  The runner registers it first: every later suite initialises libgc,
--  which happens once per process.

with AUnit;
with AUnit.Test_Cases;

package Prestart_Suite is

   type Prestart_Test is new AUnit.Test_Cases.Test_Case with null record;

   overriding procedure Register_Tests (T : in out Prestart_Test);

   overriding function Name (T : Prestart_Test) return AUnit.Message_String;

end Prestart_Suite;
