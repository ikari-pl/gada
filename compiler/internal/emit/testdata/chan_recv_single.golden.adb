with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Async.Channels.Bounded;

package body P is

   package Channels_Of_Int is new Gada.Async.Channels.Bounded (Element_Type =>
         Gada.Core.Ints.Int, Default_Element => 0);
   package Channels_Of_String is new Gada.Async.Channels.Bounded (Element_Type
         => String, Default_Element => "");

   procedure RecvInt (C : Channels_Of_Int.Channel);
   procedure RecvString (C : Channels_Of_String.Channel);

   procedure RecvInt (C : Channels_Of_Int.Channel) is
      V : Gada.Core.Ints.Int;
   begin
      declare
         Gada_Discard_OK : Boolean;
      begin
         Channels_Of_Int.Receive (C, V, Gada_Discard_OK);
      end;
      Channels_Of_Int.Send (C, V + 1);
   end RecvInt;

   procedure RecvString (C : Channels_Of_String.Channel) is
      S : String;
   begin
      declare
         Gada_Discard_OK : Boolean;
      begin
         Channels_Of_String.Receive (C, S, Gada_Discard_OK);
      end;
      Channels_Of_String.Send (C, S);
   end RecvString;

end P;
