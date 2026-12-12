with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Async.Channels.Bounded;
with Gada.Async.Selector;

package body P is

   package Channels_Of_Int is new Gada.Async.Channels.Bounded (Element_Type =>
         Gada.Core.Ints.Int, Default_Element => 0);

   package Selectors_Of_Int is new Gada.Async.Selector
     (Element_Type    => Gada.Core.Ints.Int,
      Default_Element => 0,
      Bnd             => Channels_Of_Int);

   procedure SelectAll (C1 : Channels_Of_Int.Channel; C2 :
         Channels_Of_Int.Channel) is
   begin
      declare
         Gada_V_1_1 : constant Selectors_Of_Int.Element_Ptr := new
               Gada.Core.Ints.Int'(0);
         Gada_V_1_2 : constant Selectors_Of_Int.Element_Ptr := new
               Gada.Core.Ints.Int'(0);
         Gada_OK_1_2 : constant Selectors_Of_Int.Boolean_Ptr := new
               Boolean'(False);
         Gada_OK_1_3 : constant Selectors_Of_Int.Boolean_Ptr := new
               Boolean'(False);
         Gada_Sel_Cases_1 : Selectors_Of_Int.Case_Array (1 .. 6);
         Gada_Sel_Idx_1 : Positive;
      begin
         Gada_Sel_Cases_1 (1) := (Kind             => Selectors_Of_Int.Recv_Op,
                         Chan             => C1,
                         Send_V           => 0,
                         Recv_V_Out       => Gada_V_1_1,
                         Recv_OK_Out      => null,
                         Timeout_Duration => 0.0);
         Gada_Sel_Cases_1 (2) := (Kind             => Selectors_Of_Int.Recv_Op,
                         Chan             => C1,
                         Send_V           => 0,
                         Recv_V_Out       => Gada_V_1_2,
                         Recv_OK_Out      => Gada_OK_1_2,
                         Timeout_Duration => 0.0);
         Gada_Sel_Cases_1 (3) := (Kind             => Selectors_Of_Int.Recv_Op,
                         Chan             => C1,
                         Send_V           => 0,
                         Recv_V_Out       => null,
                         Recv_OK_Out      => Gada_OK_1_3,
                         Timeout_Duration => 0.0);
         Gada_Sel_Cases_1 (4) := (Kind             => Selectors_Of_Int.Recv_Op,
                         Chan             => C1,
                         Send_V           => 0,
                         Recv_V_Out       => null,
                         Recv_OK_Out      => null,
                         Timeout_Duration => 0.0);
         Gada_Sel_Cases_1 (5) := (Kind             => Selectors_Of_Int.Send_Op,
                         Chan             => C2,
                         Send_V           => 42,
                         Recv_V_Out       => null,
                         Recv_OK_Out      => null,
                         Timeout_Duration => 0.0);
         Gada_Sel_Cases_1 (6) := (Kind             =>
               Selectors_Of_Int.Default_Op,
                         Chan             => Channels_Of_Int.No_Channel,
                         Send_V           => 0,
                         Recv_V_Out       => null,
                         Recv_OK_Out      => null,
                         Timeout_Duration => 0.0);
         Gada_Sel_Idx_1 := Selectors_Of_Int.Select_One (Gada_Sel_Cases_1);
         case Gada_Sel_Idx_1 is
            when 1 =>
               declare
                  V : Gada.Core.Ints.Int := Gada_V_1_1.all;
               begin
                  Channels_Of_Int.Send (C2, V);
               end;
            when 2 =>
               declare
                  V : Gada.Core.Ints.Int := Gada_V_1_2.all;
                  Ok : Boolean := Gada_OK_1_2.all;
               begin
                  if Ok then
                     Channels_Of_Int.Send (C2, V);
                  end if;
               end;
            when 3 =>
               declare
                  Ok : Boolean := Gada_OK_1_3.all;
               begin
                  if Ok then
                     Channels_Of_Int.Send (C2, 0);
                  end if;
               end;
            when 4 =>
               Channels_Of_Int.Send (C2, 0);
            when 5 =>
               null;
            when 6 =>
               null;
            when others =>
               null;
         end case;
      end;
   end SelectAll;

end P;
