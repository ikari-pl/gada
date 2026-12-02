--  Gada.Core.Memory.Stacks body — thin layer over the switch protocol
--  in gada_core_memory_roots.c (bound in the private Libgc child).

with Interfaces.C;

with Gada.Core.Memory.Libgc;

package body Gada.Core.Memory.Stacks is

   function Allocate
     (Size : System.Storage_Elements.Storage_Count) return System.Address
   is
   begin
      return Libgc.Gada_Stack_Allocate (Interfaces.C.size_t (Size));
   end Allocate;

   procedure Free (Low : System.Address) is
   begin
      Libgc.Gada_Stack_Free (Low);
   end Free;

   procedure Switch
     (From      : System.Address;
      To        : System.Address;
      Do_Switch : Switch_Procedure)
   is
   begin
      Libgc.Gada_Switch (From, To, Libgc.Switch_Proc (Do_Switch));
   end Switch;

   procedure Entered is
   begin
      Libgc.Gada_Stack_Entered;
   end Entered;

end Gada.Core.Memory.Stacks;
