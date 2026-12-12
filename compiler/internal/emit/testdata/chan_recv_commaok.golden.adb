with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Async.Channels.Bounded;

package body P is

   package Channels_Of_Int is new Gada.Async.Channels.Bounded (Element_Type =>
         Gada.Core.Ints.Int, Default_Element => 0);
   package Channels_Of_String is new Gada.Async.Channels.Bounded (Element_Type
         => String, Default_Element => "");

   procedure RecvCommaOk (C : Channels_Of_Int.Channel);
   procedure RecvCommaOkString (C : Channels_Of_String.Channel);

   procedure RecvCommaOk (C : Channels_Of_Int.Channel) is
      V : Gada.Core.Ints.Int;
      Ok : Boolean;
   begin
      Channels_Of_Int.Receive (C, V, Ok);
      if Ok then
         Channels_Of_Int.Send (C, V + 1);
      end if;
   end RecvCommaOk;

   procedure RecvCommaOkString (C : Channels_Of_String.Channel) is
      S : String;
      Ok : Boolean;
   begin
      Channels_Of_String.Receive (C, S, Ok);
      if Ok then
         Channels_Of_String.Send (C, S);
      end if;
   end RecvCommaOkString;

end P;
