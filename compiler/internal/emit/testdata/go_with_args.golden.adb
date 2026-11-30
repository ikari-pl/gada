with Gada.Async.Channels.Bounded;
with Gada.Async.Scheduler;
with Ada.Unchecked_Conversion;
with Ada.Unchecked_Deallocation;
with System;

package body P is

   package Channels_Of_Integer is new Gada.Async.Channels.Bounded (Element_Type
         => Integer);

   procedure Relay (Ping : Channels_Of_Integer.Channel; Pong :
         Channels_Of_Integer.Channel) is
      V : Integer;
   begin
      declare
         Gada_Discard_OK : Boolean;
      begin
         Channels_Of_Integer.Receive (Ping, V, Gada_Discard_OK);
      end;
      Channels_Of_Integer.Send (Pong, V);
   end Relay;

   procedure Start is
      A : Channels_Of_Integer.Channel := Channels_Of_Integer.Make (1);
      B : Channels_Of_Integer.Channel := Channels_Of_Integer.Make (1);
      type Gada_Go_Closure_1 is record
         Ping : Channels_Of_Integer.Channel;
         Pong : Channels_Of_Integer.Channel;
      end record;
      type Gada_Go_Closure_1_Access is access Gada_Go_Closure_1;
      function Gada_Go_Closure_1_From_Address is new Ada.Unchecked_Conversion
            (System.Address, Gada_Go_Closure_1_Access);
      function Gada_Closure_Addr_1 is new Ada.Unchecked_Conversion
            (Gada_Go_Closure_1_Access, System.Address);
      procedure Gada_Go_Closure_1_Free is new Ada.Unchecked_Deallocation
            (Gada_Go_Closure_1, Gada_Go_Closure_1_Access);
      function Gada_Allocate_Closure_1 (Ping : Channels_Of_Integer.Channel; Pong
            : Channels_Of_Integer.Channel) return System.Address is
      begin
         return Gada_Closure_Addr_1 (new Gada_Go_Closure_1'(Ping => Ping, Pong
               => Pong));
      end Gada_Allocate_Closure_1;
      procedure Gada_Go_Worker_1 is
         Gada_Go_Closure_1_Obj : Gada_Go_Closure_1_Access :=
               Gada_Go_Closure_1_From_Address (Gada.Async.Scheduler.Closure
               (Gada.Async.Scheduler.Current));
         Ping : constant Channels_Of_Integer.Channel :=
               Gada_Go_Closure_1_Obj.Ping;
         Pong : constant Channels_Of_Integer.Channel :=
               Gada_Go_Closure_1_Obj.Pong;
      begin
         Gada_Go_Closure_1_Free (Gada_Go_Closure_1_Obj);
         Relay (Ping, Pong);
      end Gada_Go_Worker_1;
      Gada_Unused_G : Gada.Async.Scheduler.Goroutine_Id;
   begin
      Gada_Unused_G := Gada.Async.Scheduler.Spawn
            (Gada_Go_Worker_1'Unrestricted_Access, Gada_Allocate_Closure_1 (A,
            B));
   end Start;

end P;
