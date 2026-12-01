--  Gada.Core.UTF8 — Go's UTF-8 rune decoding for `for i, r := range s`.
--
--  Go strings are byte sequences; ranging over one yields, per step, the
--  byte offset of a rune and the rune decoded from the bytes there
--  (roadmap/09-language-completeness.md, "range over ... strings").
--  Emitted Ada keeps a Go string as a String whose Characters are the
--  bytes, so the compiler calls Decode_Rune at each offset.
--
--  Semantics follow unicode/utf8.DecodeRuneInString:
--    - a well-formed sequence of 1 to 4 bytes yields its code point and
--      its length;
--    - anything else — a stray continuation byte, an overlong form, a
--      surrogate (U+D800..U+DFFF), a value above U+10FFFF, or a sequence
--      cut short by the end of S — yields Rune_Error (U+FFFD) with
--      Width 1, so the next step resumes at the following byte.
--
--  SPARK posture: `SPARK_Mode => On`. Pure, no globals, no heap.

package Gada.Core.UTF8 with SPARK_Mode => On is

   Rune_Error : constant := 16#FFFD#;

   procedure Decode_Rune
     (S     : String;
      Pos   : Positive;
      R     : out Integer;
      Width : out Positive)
     with Pre  => Pos in S'Range,
          Post => Width <= 4 and then Width <= S'Last - Pos + 1;

end Gada.Core.UTF8;
