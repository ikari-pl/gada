with Interfaces; use Interfaces;
with Ring_Config;

package Ring_Types is
   pragma Pure;
   Capacity : constant Unsigned_32 := Ring_Config.Capacity;
   Max_Grab : constant Unsigned_32 := (Capacity + 1) / 2;
   type Batch_T is array (Unsigned_32 range 0 .. Max_Grab - 1) of Unsigned_32;
end Ring_Types;
