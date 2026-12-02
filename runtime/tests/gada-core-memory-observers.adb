with Interfaces.C;
with System.Address_To_Access_Conversions;

with Gada.Core.Memory.Libgc;

package body Gada.Core.Memory.Observers is

   use type Interfaces.C.int;

   --  The slot a Weak_Ref names: one address in pointer-free memory.
   package Slots is new System.Address_To_Access_Conversions
     (System.Address);

   function Watch (Target : System.Address) return Weak_Ref is
      Slot : constant System.Address :=
        Allocate_Atomic (System.Address'Max_Size_In_Storage_Elements);
      Result : Interfaces.C.int;
   begin
      Slots.To_Pointer (Slot).all := Target;
      Result := Libgc.GC_General_Register_Disappearing_Link (Slot, Target);
      --  0 is GC_SUCCESS; the slot is fresh, so GC_DUPLICATE cannot
      --  happen, and libgc reports out-of-memory through its handler.
      pragma Assert (Result = 0);
      return Weak_Ref (Slot);
   end Watch;

   function Is_Collected (W : Weak_Ref) return Boolean is
      Value : System.Address;
   begin
      Libgc.GC_Alloc_Lock;
      Value := Slots.To_Pointer (System.Address (W)).all;
      Libgc.GC_Alloc_Unlock;
      return System."=" (Value, System.Null_Address);
   end Is_Collected;

end Gada.Core.Memory.Observers;
