with Atomics;
with Ring_Config;

package body Ring is

   use Atomics;

   function Put (R : in out Ring_T; V : Unsigned_32) return Boolean is
      H : constant Unsigned_32 := Load_4 (R.Head'Address, Acquire);
      T : constant Unsigned_32 := Load_4 (R.Tail'Address, Relaxed);
   begin
      if T - H >= Capacity then
         return False;
      end if;
      if Ring_Config.Publish_Before_Write then
         --  deliberately wrong order
         Store_4 (R.Tail'Address, T + 1, Ring_Config.Tail_Store_Order);
         Store_4 (R.Buf (T mod Capacity)'Address, V, Relaxed);
      else
         Store_4 (R.Buf (T mod Capacity)'Address, V, Relaxed);
         Store_4 (R.Tail'Address, T + 1, Ring_Config.Tail_Store_Order);
      end if;
      return True;
   end Put;

   function Get (R : in out Ring_T) return Unsigned_32 is
      H : aliased Unsigned_32;
      T : Unsigned_32;
      X : Unsigned_32;
   begin
      loop
         H := Load_4 (R.Head'Address, Acquire);
         T := Load_4 (R.Tail'Address, Relaxed);
         if T = H then
            return 0;
         end if;
         X := Load_4 (R.Buf (H mod Capacity)'Address, Relaxed);
         if Compare_Exchange_4
              (R.Head'Address, H'Address, H + 1, False, Release,
               Ring_Config.Cas_Failure_Order)
         then
            return X;
         end if;
      end loop;
   end Get;

   function Grab
     (R : in out Ring_T; Batch : not null access Batch_T) return Unsigned_32 is
      H : aliased Unsigned_32;
      T : Unsigned_32;
      N : Unsigned_32;
   begin
      Batch.all := (others => 0);
      loop
         H := Load_4 (R.Head'Address, Acquire);
         T := Load_4 (R.Tail'Address, Ring_Config.Thief_Tail_Load_Order);
         N := T - H;
         N := N - N / 2;
         if N = 0 then
            return 0;
         end if;
         --  H and T were read inconsistently: retry (as runqgrab does).
         if N <= Max_Grab then
            for I in 0 .. N - 1 loop
               Batch (I) :=
                 Load_4 (R.Buf ((H + I) mod Capacity)'Address, Relaxed);
            end loop;
            if Compare_Exchange_4
                 (R.Head'Address, H'Address, H + N, False, Release,
               Ring_Config.Cas_Failure_Order)
            then
               return N;
            end if;
         end if;
      end loop;
   end Grab;

end Ring;
