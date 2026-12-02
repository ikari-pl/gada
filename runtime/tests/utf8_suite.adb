--  UTF8_Suite body — see spec for test rationale.

with AUnit.Assertions; use AUnit.Assertions;

with Gada.Core.Ints; use Gada.Core.Ints;
with Gada.Core.UTF8; use Gada.Core.UTF8;

package body UTF8_Suite is

   overriding function Name
     (T : UTF8_Test) return AUnit.Message_String is
     (AUnit.Format ("Gada.Core.UTF8 suite"));

   overriding procedure Register_Tests (T : in out UTF8_Test) is
      use AUnit.Test_Cases.Registration;
   begin
      Register_Routine
        (T, Test_Valid'Access,
         "1- to 4-byte sequences decode to their code point and length");
      Register_Routine
        (T, Test_Invalid'Access,
         "malformed bytes decode to U+FFFD with width 1");
      Register_Routine
        (T, Test_Truncated'Access,
         "a sequence cut short by the end of the string is U+FFFD/1");
      Register_Routine
        (T, Test_Encode'Access,
         "Encode_Rune: 1- to 4-byte forms, U+FFFD for non-runes");
      Register_Routine
        (T, Test_Offset_Base'Access,
         "decoding honours a String whose 'First is not 1");
   end Register_Tests;


   function C (N : Natural) return Character is (Character'Val (N));

   procedure Check
     (S : String; Pos : Positive; Rune, Len : Natural; Msg : String)
   is
      R : Integer;
      W : Positive;
   begin
      Decode_Rune (S, Pos, R, W);
      Assert (R = Rune, Msg & ": rune" & R'Image);
      Assert (W = Len, Msg & ": width" & W'Image);
   end Check;

   procedure Test_Valid (T : in out AUnit.Test_Cases.Test_Case'Class) is
      pragma Unreferenced (T);
   begin
      Check ("a", 1, 97, 1, "ASCII");
      Check (C (0) & "", 1, 0, 1, "NUL");
      Check (C (16#7F#) & "", 1, 16#7F#, 1, "DEL");
      Check (C (16#C3#) & C (16#A9#), 1, 16#E9#, 2, "U+00E9");
      Check (C (16#C2#) & C (16#80#), 1, 16#80#, 2, "U+0080 (min 2-byte)");
      Check (C (16#DF#) & C (16#BF#), 1, 16#7FF#, 2, "U+07FF");
      Check (C (16#E0#) & C (16#A0#) & C (16#80#), 1, 16#800#, 3,
             "U+0800 (min 3-byte)");
      Check (C (16#E2#) & C (16#82#) & C (16#AC#), 1, 16#20AC#, 3,
             "U+20AC euro");
      Check (C (16#ED#) & C (16#9F#) & C (16#BF#), 1, 16#D7FF#, 3,
             "U+D7FF (below surrogates)");
      Check (C (16#EF#) & C (16#BF#) & C (16#BD#), 1, 16#FFFD#, 3,
             "a literal U+FFFD is width 3");
      Check (C (16#F0#) & C (16#90#) & C (16#80#) & C (16#80#), 1,
             16#10000#, 4, "U+10000 (min 4-byte)");
      Check (C (16#F0#) & C (16#9F#) & C (16#98#) & C (16#80#), 1,
             16#1F600#, 4, "U+1F600");
      Check (C (16#F4#) & C (16#8F#) & C (16#BF#) & C (16#BF#), 1,
             16#10FFFF#, 4, "U+10FFFF (max)");
      Check ("x" & C (16#C3#) & C (16#A9#), 2, 16#E9#, 2,
             "decode at an inner offset");
   end Test_Valid;

   procedure Test_Invalid (T : in out AUnit.Test_Cases.Test_Case'Class) is
      pragma Unreferenced (T);
   begin
      Check (C (16#80#) & "a", 1, Rune_Error, 1, "stray continuation");
      Check (C (16#BF#) & "", 1, Rune_Error, 1, "stray continuation BF");
      Check (C (16#C0#) & C (16#80#), 1, Rune_Error, 1, "overlong C0");
      Check (C (16#C1#) & C (16#BF#), 1, Rune_Error, 1, "overlong C1");
      Check (C (16#F5#) & C (16#80#) & C (16#80#) & C (16#80#), 1,
             Rune_Error, 1, "lead F5");
      Check (C (16#FF#) & "", 1, Rune_Error, 1, "lead FF");
      Check (C (16#C3#) & "a", 1, Rune_Error, 1, "2-byte, bad second");
      Check (C (16#E0#) & C (16#80#) & C (16#80#), 1, Rune_Error, 1,
             "overlong 3-byte (E0 80)");
      Check (C (16#ED#) & C (16#A0#) & C (16#80#), 1, Rune_Error, 1,
             "surrogate U+D800");
      Check (C (16#E2#) & C (16#82#) & "a", 1, Rune_Error, 1,
             "3-byte, bad third");
      Check (C (16#F0#) & C (16#80#) & C (16#80#) & C (16#80#), 1,
             Rune_Error, 1, "overlong 4-byte (F0 80)");
      Check (C (16#F4#) & C (16#90#) & C (16#80#) & C (16#80#), 1,
             Rune_Error, 1, "above U+10FFFF (F4 90)");
      Check (C (16#F0#) & C (16#9F#) & C (16#98#) & "a", 1, Rune_Error, 1,
             "4-byte, bad fourth");
   end Test_Invalid;

   procedure Test_Truncated (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
   begin
      Check (C (16#C3#) & "", 1, Rune_Error, 1, "2-byte lead at end");
      Check (C (16#E2#) & C (16#82#), 1, Rune_Error, 1, "3-byte cut at 2");
      Check (C (16#F0#) & C (16#9F#) & C (16#98#), 1, Rune_Error, 1,
             "4-byte cut at 3");
   end Test_Truncated;

   procedure Test_Offset_Base
     (T : in out AUnit.Test_Cases.Test_Case'Class)
   is
      pragma Unreferenced (T);
      Full : constant String := "ab" & C (16#C3#) & C (16#A9#) & "z";
   begin
      --  Full (3 .. 5) has 'First = 3, like a Go substring s[2:].
      Check (Full (3 .. 5), 3, 16#E9#, 2, "slice with 'First = 3");
      Check (Full (3 .. 3), 3, Rune_Error, 1, "cut by the slice bound");
      Check (Full (5 .. 5), 5, Character'Pos ('z'), 1, "last byte");
   end Test_Offset_Base;

   --  Expected bytes are Go's []byte(string(r)) for each r.
   procedure Test_Encode (T : in out AUnit.Test_Cases.Test_Case'Class) is
      pragma Unreferenced (T);
      function B (Codes : String) return String is (Codes);
      FFFD : constant String :=
        [Character'Val (16#EF#), Character'Val (16#BF#),
         Character'Val (16#BD#)];
   begin
      Assert (Encode_Rune (Int64'(65)) = "A", "'A'");
      Assert (Encode_Rune (Int64'(16#E9#)) =
                B ([Character'Val (16#C3#), Character'Val (16#A9#)]),
              "U+00E9");
      Assert (Encode_Rune (Int64'(16#20AC#)) =
                B ([Character'Val (16#E2#), Character'Val (16#82#),
                    Character'Val (16#AC#)]),
              "U+20AC");
      Assert (Encode_Rune (Int64'(16#1_F600#)) =
                B ([Character'Val (16#F0#), Character'Val (16#9F#),
                    Character'Val (16#98#), Character'Val (16#80#)]),
              "U+1F600");
      Assert (Encode_Rune (Int64'(-1)) = FFFD, "negative is not a rune");
      Assert (Encode_Rune (Int64'(16#D800#)) = FFFD, "surrogate");
      Assert (Encode_Rune (Int64'(16#11_0000#)) = FFFD, "past U+10FFFF");
      Assert (Encode_Rune (Uint64'(97)) = "a", "unsigned 'a'");
      Assert (Encode_Rune (Uint64'Last) = FFFD, "huge unsigned");
   end Test_Encode;

end UTF8_Suite;
