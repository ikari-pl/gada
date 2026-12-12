with System.Atomic_Operations.Exchange;

package body Ring is

   package X is new System.Atomic_Operations.Exchange (A32);

   function Put (R : in out Ring_T; V : Unsigned_32) return Boolean is
      H : constant A32 := R.Head;
      T : constant A32 := R.Tail;
   begin
      if T - H >= A32 (Capacity) then
         return False;
      end if;
      R.Buf (Unsigned_32 (T) mod Capacity) := A32 (V);
      R.Tail := T + 1;
      return True;
   end Put;

   function Get (R : in out Ring_T) return Unsigned_32 is
      H : aliased A32;
      T : A32;
      Y : A32;
   begin
      loop
         H := R.Head;
         T := R.Tail;
         if T = H then
            return 0;
         end if;
         Y := R.Buf (Unsigned_32 (H) mod Capacity);
         if X.Atomic_Compare_And_Exchange (R.Head, H, H + 1) then
            return Unsigned_32 (Y);
         end if;
      end loop;
   end Get;

   function Grab
     (R : in out Ring_T; Batch : not null access Batch_T) return Unsigned_32 is
      H : aliased A32;
      T : A32;
      N : Unsigned_32;
   begin
      Batch.all := (others => 0);
      loop
         H := R.Head;
         T := R.Tail;
         N := Unsigned_32 (T - H);
         N := N - N / 2;
         if N = 0 then
            return 0;
         end if;
         if N <= Max_Grab then
            for I in 0 .. N - 1 loop
               Batch (I) :=
                 Unsigned_32 (R.Buf ((Unsigned_32 (H) + I) mod Capacity));
            end loop;
            if X.Atomic_Compare_And_Exchange (R.Head, H, H + A32 (N)) then
               return N;
            end if;
         end if;
      end loop;
   end Grab;

end Ring;
