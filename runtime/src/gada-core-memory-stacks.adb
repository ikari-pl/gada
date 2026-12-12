--  Gada.Core.Memory.Stacks body — thin layer over the switch protocol
--  in gada_core_memory_roots.c (bound in the private Libgc child), plus
--  the secondary stack of each coroutine.

with Ada.Unchecked_Conversion;
with Interfaces.C;

--  GNAT offers no public way to create a secondary stack or to change
--  which one a task uses.
pragma Warnings (Off, "*internal GNAT unit*");
with System.Parameters;
with System.Secondary_Stack;
with System.Soft_Links;
pragma Warnings (On, "*internal GNAT unit*");

with Gada.Core.Memory.Libgc;

package body Gada.Core.Memory.Stacks is

   package SS renames System.Secondary_Stack;

   function To_Secondary is new Ada.Unchecked_Conversion
     (Source => System.Address, Target => SS.SS_Stack_Ptr);

   --  Initial size of a coroutine's secondary stack; GNAT grows it from
   --  the heap on demand.
   Secondary_Size : constant := 8 * 1024;

   function Allocate
     (Size : System.Storage_Elements.Storage_Count) return System.Address
   is
      Secondary : SS.SS_Stack_Ptr := null;
      Low       : System.Address;
   begin
      SS.SS_Init (Secondary, System.Parameters.Size_Type'(Secondary_Size));
      Low := Libgc.Gada_Stack_Allocate
        (Interfaces.C.size_t (Size), Secondary.all'Address, Secondary_Size);
      if System."=" (Low, System.Null_Address) then
         SS.SS_Free (Secondary);
      end if;
      return Low;
   end Allocate;

   procedure Free (Low : System.Address) is
      Secondary : SS.SS_Stack_Ptr :=
        To_Secondary (Libgc.Gada_Stack_Secondary (Low));
   begin
      --  Unlink it from the collector's list before it goes away.
      Libgc.Gada_Stack_Free (Low);
      SS.SS_Free (Secondary);
   end Free;

   procedure Switch
     (From      : System.Address;
      To        : System.Address;
      Do_Switch : Switch_Procedure)
   is
      Mine : constant SS.SS_Stack_Ptr := System.Soft_Links.Get_Sec_Stack.all;
   begin
      Libgc.Gada_Switch
        (From, To, Libgc.Switch_Proc (Do_Switch), Mine.all'Address);
      --  Back on this stack. The thread has run other stacks since, and
      --  it need not be the thread this one was left on (ADR-0014,
      --  item 1): either way the thread now running this stack must
      --  use this stack's secondary stack. Set_Sec_Stack finds the
      --  current task afresh inside the GNAT runtime, so it acts on
      --  the right one.
      System.Soft_Links.Set_Sec_Stack.all (Mine);
   end Switch;

   procedure Entered (Low : System.Address) is
   begin
      System.Soft_Links.Set_Sec_Stack.all
        (To_Secondary (Libgc.Gada_Stack_Secondary (Low)));
   end Entered;

   procedure Set_Entry (Low, Entry_Point : System.Address) is
   begin
      Libgc.Gada_Stack_Set_Entry (Low, Entry_Point);
   end Set_Entry;

   function Entry_Of (Low : System.Address) return System.Address is
     (Libgc.Gada_Stack_Entry (Low));

   function Exit_Of (Low : System.Address) return System.Address is
     (Libgc.Gada_Stack_Exit (Low));

end Gada.Core.Memory.Stacks;
