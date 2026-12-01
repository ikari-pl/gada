with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Async.Channels.Bounded;

package body P is

   package Channels_Of_Int is new Gada.Async.Channels.Bounded (Element_Type =>
         Gada.Core.Ints.Int, Default_Element => 0);
   package Channels_Of_String is new Gada.Async.Channels.Bounded (Element_Type
         => String, Default_Element => "");

   procedure Produce (C : Channels_Of_Int.Channel);
   procedure Drain (C : Channels_Of_Int.Channel);
   procedure CloseString (C : Channels_Of_String.Channel);

   procedure Produce (C : Channels_Of_Int.Channel) is
   begin
      Channels_Of_Int.Send (C, 1);
      Channels_Of_Int.Send (C, 2);
      Channels_Of_Int.Close (C);
   end Produce;

   procedure Drain (C : Channels_Of_Int.Channel) is
      V : Gada.Core.Ints.Int;
      Ok : Boolean;
   begin
      Channels_Of_Int.Receive (C, V, Ok);
      if not Ok then
         return;
      end if;
      Channels_Of_Int.Send (C, V);
      Channels_Of_Int.Close (C);
   end Drain;

   procedure CloseString (C : Channels_Of_String.Channel) is
   begin
      Channels_Of_String.Close (C);
   end CloseString;

end P;
