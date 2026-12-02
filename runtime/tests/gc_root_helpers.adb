with System.Address_To_Access_Conversions;

package body Gc_Root_Helpers is

   package Ints is new System.Address_To_Access_Conversions (Integer);
   package Addrs is new System.Address_To_Access_Conversions (Addr_Array);

   function Magic_Of (I : Positive) return Integer is (I * 7919);

   procedure Fill (Cells : out Addr_Array; Refs : out Ref_Array) is
   begin
      for I in Cells'Range loop
         Cells (I) := Gada.Core.Memory.Allocate (16);
         Ints.To_Pointer (Cells (I)).all := Magic_Of (I);
         Refs (I) := Gada.Core.Memory.Observers.Watch (Cells (I));
      end loop;
   end Fill;

   --  Plain loops, not 'Reduce over an iterated aggregate: GNAT 14.2
   --  (CI's Linux compiler) crashes on that form here.
   function Collected_Count (Refs : Ref_Array) return Natural is
      N : Natural := 0;
   begin
      for R of Refs loop
         if Gada.Core.Memory.Observers.Is_Collected (R) then
            N := @ + 1;
         end if;
      end loop;
      return N;
   end Collected_Count;

   function Intact_Count (Cells : Addr_Array) return Natural is
      N : Natural := 0;
   begin
      for I in Cells'Range loop
         if Ints.To_Pointer (Cells (I)).all = Magic_Of (I) then
            N := @ + 1;
         end if;
      end loop;
      return N;
   end Intact_Count;

   function Secondary_Cells (Refs : out Ref_List) return Addr_List is
   begin
      return Cells : Addr_List (Refs'Range) do
         for I in Cells'Range loop
            Cells (I) := Gada.Core.Memory.Allocate (16);
            Ints.To_Pointer (Cells (I)).all := Magic_Of (I);
            Refs (I) := Gada.Core.Memory.Observers.Watch (Cells (I));
         end loop;
      end return;
   end Secondary_Cells;

   function Collected_Count (Refs : Ref_List) return Natural is
      N : Natural := 0;
   begin
      for R of Refs loop
         if Gada.Core.Memory.Observers.Is_Collected (R) then
            N := @ + 1;
         end if;
      end loop;
      return N;
   end Collected_Count;

   function Intact_Count (Cells : Addr_List) return Natural is
      N : Natural := 0;
   begin
      for I in Cells'Range loop
         if Ints.To_Pointer (Cells (I)).all = Magic_Of (I) then
            N := @ + 1;
         end if;
      end loop;
      return N;
   end Intact_Count;

   function Cells_At (Block : System.Address) return Addr_Array_Access is
     (Addr_Array_Access (Addrs.To_Pointer (Block)));

end Gc_Root_Helpers;
