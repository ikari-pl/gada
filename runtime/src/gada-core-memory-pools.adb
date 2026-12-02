--  Gada.Core.Memory.Pools body.

package body Gada.Core.Memory.Pools is

   use type System.Storage_Elements.Storage_Count;

   overriding procedure Allocate
     (Pool                     : in out Uncollectable_Pool;
      Storage_Address          : out System.Address;
      Size_In_Storage_Elements : System.Storage_Elements.Storage_Count;
      Alignment                : System.Storage_Elements.Storage_Count)
   is
      pragma Unreferenced (Pool);
   begin
      if Alignment > Max_Alignment then
         raise Storage_Error
           with "Gada.Core.Memory.Pools: alignment" & Alignment'Image
                & " exceeds the collector's" & Max_Alignment'Image;
      end if;
      Storage_Address := Allocate_Uncollectable (Size_In_Storage_Elements);
   end Allocate;

   overriding procedure Deallocate
     (Pool                     : in out Uncollectable_Pool;
      Storage_Address          : System.Address;
      Size_In_Storage_Elements : System.Storage_Elements.Storage_Count;
      Alignment                : System.Storage_Elements.Storage_Count)
   is
      pragma Unreferenced (Pool, Size_In_Storage_Elements, Alignment);
   begin
      Free_Uncollectable (Storage_Address);
   end Deallocate;

   overriding function Storage_Size
     (Pool : Uncollectable_Pool)
      return System.Storage_Elements.Storage_Count
   is
      pragma Unreferenced (Pool);
   begin
      return System.Storage_Elements.Storage_Count'Last;
   end Storage_Size;

end Gada.Core.Memory.Pools;
