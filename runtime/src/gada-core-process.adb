--  Body of Gada.Core.Process — see spec for the Go-semantics contract.

with Ada.Characters.Latin_1;
with Ada.Real_Time;
with Ada.Text_IO;
with GNAT.OS_Lib;
with System.Atomic_Operations.Integer_Arithmetic;

package body Gada.Core.Process is

   use type Ada.Exceptions.Exception_Id;

   Handler : Exit_Handler := null;

   --  Goroutines unwinding a panic (Panic_Begins / Panic_Ends), updated
   --  from any worker thread.
   type Panic_Counter is new Integer with Atomic;
   package Counter_Ops is
     new System.Atomic_Operations.Integer_Arithmetic (Panic_Counter);
   Running : aliased Panic_Counter := 0;

   procedure Panic_Begins is
   begin
      Counter_Ops.Atomic_Add (Running, 1);
   end Panic_Begins;

   procedure Panic_Ends is
   begin
      Counter_Ops.Atomic_Subtract (Running, 1);
   end Panic_Ends;

   function Running_Panics return Natural is
   begin
      return Natural'Max (0, Integer (Running));
   end Running_Panics;

   --  How long Exit_Main waits for panicking goroutines: their
   --  deferred calls should not take long (Go yields 1000 times).
   Panic_Wait_Polls : constant := 500;
   Panic_Wait_Poll  : constant Ada.Real_Time.Time_Span :=
     Ada.Real_Time.Milliseconds (1);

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
      for Poll in 1 .. Panic_Wait_Polls loop
         exit when Running_Panics = 0;
         delay until
           Ada.Real_Time."+" (Ada.Real_Time.Clock, Panic_Wait_Poll);
      end loop;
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
      if Is_Fatal (E) then
         Fatal (E);
      else
         Report ("panic: " & Runtime_Error_Text (E), E);
      end if;
   end Unhandled;

   function Is_Fatal
     (E : Ada.Exceptions.Exception_Occurrence) return Boolean is
   begin
      return Ada.Exceptions.Exception_Identity (E) = Storage_Error'Identity;
   end Is_Fatal;

   procedure Fatal (E : Ada.Exceptions.Exception_Occurrence) is
      Msg : constant String := Ada.Exceptions.Exception_Message (E);
   begin
      if Msg = "stack overflow" then
         Report
           ("runtime: goroutine stack exceeds 1000000000-byte limit"
            & Ada.Characters.Latin_1.LF & "fatal error: stack overflow", E);
      else
         Report ("fatal error: runtime: out of memory", E);
      end if;
   end Fatal;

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
      if (Msg'Length >= Conv'Length
          and then Msg (Msg'First .. Msg'First + Conv'Length - 1) = Conv)
        or else Msg = Send_On_Closed or else Msg = Close_Of_Closed
        or else Msg = Close_Of_Nil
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
