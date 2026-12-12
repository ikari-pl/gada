--  Correct; CAS failure order Acquire (GNAT-LLVM turns a CAS with a Relaxed order into seq_cst,seq_cst).
package Ring_Config is
   pragma Pure;
   Capacity : constant := 2;   --  ring slots (power of two)
   Items    : constant := 3;   --  items the owner pushes
   Thieves  : constant := 2;   --  thief threads

   --  Memory orders as GCC __atomic model numbers
   --  (0 relaxed, 2 acquire, 3 release, 5 seq_cst).
   Relaxed : constant := 0;
   Acquire : constant := 2;
   Release : constant := 3;

   Tail_Store_Order       : constant := Release;  --  owner publishing tail
   Thief_Tail_Load_Order  : constant := Acquire;  --  thief reading tail
   Cas_Failure_Order      : constant := Acquire;  --  head CAS, failure side
   Publish_Before_Write   : constant Boolean := False;
end Ring_Config;
