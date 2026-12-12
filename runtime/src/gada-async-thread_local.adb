--  Gada.Async.Thread_Local body. See the spec for why each
--  subprogram holds an assembler barrier.

with System.Machine_Code;
with System.Storage_Elements;

package body Gada.Async.Thread_Local is

   package SSE renames System.Storage_Elements;

   --  Held as an integer because a thread-local variable may only be
   --  initialised with a static expression, and Null_Address is not
   --  one.
   Slot : SSE.Integer_Address := 0;
   pragma Thread_Local_Storage (Slot);

   function Get return System.Address is
   begin
      System.Machine_Code.Asm ("", Volatile => True);
      return SSE.To_Address (Slot);
   end Get;

   procedure Set (Value : System.Address) is
   begin
      System.Machine_Code.Asm ("", Volatile => True);
      Slot := SSE.To_Integer (Value);
   end Set;

end Gada.Async.Thread_Local;
