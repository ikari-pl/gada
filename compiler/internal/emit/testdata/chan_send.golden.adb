with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Async.Channels.Bounded;

package body P is

   package Channels_Of_Int is new Gada.Async.Channels.Bounded (Element_Type =>
         Gada.Core.Ints.Int, Default_Element => 0);
   package Channels_Of_String is new Gada.Async.Channels.Bounded (Element_Type
         => String, Default_Element => "");

   procedure SendInts (C : Channels_Of_Int.Channel);
   procedure SendStrings (C : Channels_Of_String.Channel);

   procedure SendInts (C : Channels_Of_Int.Channel) is
      X : Gada.Core.Ints.Int := 42;
   begin
      Channels_Of_Int.Send (C, 1);
      Channels_Of_Int.Send (C, X);
   end SendInts;

   procedure SendStrings (C : Channels_Of_String.Channel) is
   begin
      Channels_Of_String.Send (C, "hello");
   end SendStrings;

end P;
