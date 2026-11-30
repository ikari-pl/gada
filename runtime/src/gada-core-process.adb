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
      Msg : constant String := Ada.Exceptions.Exception_Message (E);
   begin
      Report
        ("panic: runtime error: "
         & (if Msg = "" then Ada.Exceptions.Exception_Name (E) else Msg),
         E);
   end Unhandled;

   procedure Unhandled_Panic (E : Ada.Exceptions.Exception_Occurrence) is
   begin
      Report ("panic: " & Ada.Exceptions.Exception_Message (E), E);
   end Unhandled_Panic;

end Gada.Core.Process;
