with Interfaces.C;

package body Gada.Async.Futex is

   procedure C_Wait
     (Word       : System.Address;
      Expected   : Unsigned_32;
      Timeout_Ns : Integer_64)
     with Import, Convention => C, External_Name => "gada_futex_wait";

   procedure C_Wake (Word : System.Address; Every : Interfaces.C.int)
     with Import, Convention => C, External_Name => "gada_futex_wake";

   procedure Wait
     (Word       : System.Address;
      Expected   : Unsigned_32;
      Timeout_Ns : Integer_64) is
   begin
      C_Wait (Word, Expected, Timeout_Ns);
   end Wait;

   procedure Wake_One (Word : System.Address) is
   begin
      C_Wake (Word, 0);
   end Wake_One;

   procedure Wake_All (Word : System.Address) is
   begin
      C_Wake (Word, 1);
   end Wake_All;

end Gada.Async.Futex;
