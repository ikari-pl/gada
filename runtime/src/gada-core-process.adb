--  Body of Gada.Core.Process — see spec for the Go-semantics contract.

with Ada.Text_IO;
with GNAT.OS_Lib;

package body Gada.Core.Process is

   Handler : Exit_Handler := null;

   procedure Set_Exit_Handler (H : Exit_Handler) is
   begin
      Handler := H;
   end Set_Exit_Handler;

   procedure Finish (Code : Integer) is
   begin
      Ada.Text_IO.Flush (Ada.Text_IO.Standard_Output);
      Ada.Text_IO.Flush (Ada.Text_IO.Standard_Error);
      if Handler /= null then
         Handler (Code);
      else
         GNAT.OS_Lib.OS_Exit (Code);
      end if;
   end Finish;

   procedure Exit_Main is
   begin
      Finish (0);
   end Exit_Main;

   --  Write First_Line to standard error after flushing standard
   --  output (so the report follows whatever main printed), then
   --  GNAT's description of E, then Finish (Panic_Exit_Status).
   procedure Report
     (First_Line : String; E : Ada.Exceptions.Exception_Occurrence);

   procedure Report
     (First_Line : String; E : Ada.Exceptions.Exception_Occurrence)
   is
      Msg : constant String := Ada.Exceptions.Exception_Message (E);
   begin
      Ada.Text_IO.Flush (Ada.Text_IO.Standard_Output);
      Ada.Text_IO.Put_Line (Ada.Text_IO.Standard_Error, First_Line);
      Ada.Text_IO.New_Line (Ada.Text_IO.Standard_Error);
      Ada.Text_IO.Put_Line
        (Ada.Text_IO.Standard_Error,
         "raised " & Ada.Exceptions.Exception_Name (E)
         & (if Msg = "" then "" else " : " & Msg));
      Finish (Panic_Exit_Status);
   end Report;

   procedure Unhandled (E : Ada.Exceptions.Exception_Occurrence) is
   begin
      Report ("panic: " & Runtime_Error_Text (E), E);
   end Unhandled;

   procedure Unhandled_Panic (E : Ada.Exceptions.Exception_Occurrence) is
   begin
      Report ("panic: " & Ada.Exceptions.Exception_Message (E), E);
   end Unhandled_Panic;

   procedure Unhandled_Panic
     (Message : String; E : Ada.Exceptions.Exception_Occurrence) is
   begin
      Report ("panic: " & Message, E);
   end Unhandled_Panic;

   --  GNAT prefixes a failed language check's message with the source
   --  location ("gada-core-slices.adb:126 index check failed"); Go's
   --  text has none. Drop a leading word that looks like "file.ad?:N".
   function Strip_Location (Msg : String) return String;

   function Strip_Location (Msg : String) return String is
   begin
      for I in Msg'Range loop
         if Msg (I) = ' ' then
            declare
               Word : String renames Msg (Msg'First .. I - 1);
            begin
               for J in Word'First .. Word'Last - 4 loop
                  if Word (J .. J + 2) = ".ad" and then Word (J + 4) = ':'
                  then
                     return Msg (I + 1 .. Msg'Last);
                  end if;
               end loop;
            end;
            exit;
         end if;
      end loop;
      return Msg;
   end Strip_Location;

   function Runtime_Error_Text
     (E : Ada.Exceptions.Exception_Occurrence) return String
   is
      Msg  : constant String :=
        Strip_Location (Ada.Exceptions.Exception_Message (E));
      Conv : constant String := "interface conversion:";
   begin
      if Msg'Length >= Conv'Length
        and then Msg (Msg'First .. Msg'First + Conv'Length - 1) = Conv
      then
         return Msg;
      elsif Msg = "divide by zero" then
         return "runtime error: integer divide by zero";
      elsif Msg = "index check failed" then
         return "runtime error: index out of range";
      elsif Msg = "access check failed" then
         return "runtime error: invalid memory address or nil pointer"
           & " dereference";
      elsif Msg = "" then
         return "runtime error: " & Ada.Exceptions.Exception_Name (E);
      end if;
      return "runtime error: " & Msg;
   end Runtime_Error_Text;

end Gada.Core.Process;
