--  Gada.Core.Memory body — delegates to the libgc-backed
--  implementation in the private child Gada.Core.Memory.Libgc.
--
--  Replacing the v1 GC means swapping this body and (optionally)
--  the private-child set; the public spec in `gada-core-memory.ads`
--  is the contract higher layers depend on. See
--  docs/adr/0005-libgc-binding-via-pkgconfig.md for the four-criterion
--  parity bar any future replacement must clear.

with Interfaces.C;

--  Where a task's secondary stack hangs; there is no public way to it.
pragma Warnings (Off, "*internal GNAT unit*");
with System.Soft_Links;
pragma Warnings (On, "*internal GNAT unit*");

with Gada.Core.Memory.Libgc;

package body Gada.Core.Memory is

   use type Interfaces.C.int;

   function Secondary_Stack return System.Address is
     (System.Soft_Links.Get_Sec_Stack.all.all'Address);

   procedure Initialize is
   begin
      Libgc.Gada_Initialize (Secondary_Stack);
   end Initialize;

   procedure Register_Thread is
   begin
      Libgc.Gada_Register_Thread (Secondary_Stack);
   end Register_Thread;

   procedure Unregister_Thread is
   begin
      Libgc.Gada_Unregister_Thread;
   end Unregister_Thread;

   function Is_Thread_Registered return Boolean is
     (Libgc.Gada_Thread_Is_Registered /= 0);

   function Allocate
     (Size : System.Storage_Elements.Storage_Count) return System.Address
   is
   begin
      return Libgc.GC_Malloc (Interfaces.C.size_t (Size));
   end Allocate;

   function Allocate_Atomic
     (Size : System.Storage_Elements.Storage_Count) return System.Address
   is
   begin
      return Libgc.GC_Malloc_Atomic (Interfaces.C.size_t (Size));
   end Allocate_Atomic;

   function Allocate_Uncollectable
     (Size : System.Storage_Elements.Storage_Count) return System.Address
   is
      Block : System.Address;
   begin
      Initialize;
      Block := Libgc.Gada_Block_Allocate (Interfaces.C.size_t (Size));
      if System."=" (Block, System.Null_Address) then
         raise Storage_Error
           with "Gada.Core.Memory.Allocate_Uncollectable: out of memory";
      end if;
      return Block;
   end Allocate_Uncollectable;

   procedure Free_Uncollectable (Addr : System.Address) is
   begin
      Libgc.Gada_Block_Free (Addr);
   end Free_Uncollectable;

   procedure Collect is
   begin
      Libgc.GC_Gcollect;
   end Collect;

   function Heap_Size
     return System.Storage_Elements.Storage_Count
   is
   begin
      return System.Storage_Elements.Storage_Count
        (Libgc.GC_Get_Heap_Size);
   end Heap_Size;

   function Total_Bytes_Allocated
     return System.Storage_Elements.Storage_Count
   is
   begin
      return System.Storage_Elements.Storage_Count
        (Libgc.GC_Get_Total_Bytes);
   end Total_Bytes_Allocated;

end Gada.Core.Memory;
