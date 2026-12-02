with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Async.Channels.Bounded;

package body P is

   package Channels_Of_Int is new Gada.Async.Channels.Bounded (Element_Type =>
         Gada.Core.Ints.Int, Default_Element => 0);
   package Channels_Of_String is new Gada.Async.Channels.Bounded (Element_Type
         => String, Default_Element => "");

   procedure ConsumeInt (C : Channels_Of_Int.Channel);
   procedure ConsumeString (C : Channels_Of_String.Channel);
   procedure MakeBuffered;

   procedure ConsumeInt (C : Channels_Of_Int.Channel) is
   begin
      null;
   end ConsumeInt;

   procedure ConsumeString (C : Channels_Of_String.Channel) is
   begin
      null;
   end ConsumeString;

   procedure MakeBuffered is
   begin
      ConsumeInt (Channels_Of_Int.Make (8));
      ConsumeInt (Channels_Of_Int.Make (1));
      ConsumeString (Channels_Of_String.Make (4));
   end MakeBuffered;

end P;
