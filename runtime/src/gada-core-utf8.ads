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
--  Encode_Rune is the other direction, Go's `string(r)` for an
--  integer r: the UTF-8 bytes of the code point, or of U+FFFD for a
--  value that is not a valid rune (negative, a surrogate, or above
--  U+10FFFF), as unicode/utf8.EncodeRune.
--
--  SPARK posture: `SPARK_Mode => On`. Pure, no globals, no heap.

with Gada.Core.Ints;

package Gada.Core.UTF8 with SPARK_Mode => On is

   Rune_Error : constant := 16#FFFD#;

   procedure Decode_Rune
     (S     : String;
      Pos   : Positive;
      R     : out Integer;
      Width : out Positive)
     with Pre  => Pos in S'Range,
          Post => Width <= 4 and then Width <= S'Last - Pos + 1;

   function Encode_Rune (R : Gada.Core.Ints.Int64) return String
     with Post => Encode_Rune'Result'Length in 1 .. 4;

   --  The unsigned form, for `string(u)` with an unsigned u: a value
   --  past Int64'Last is not a rune either.
   function Encode_Rune (R : Gada.Core.Ints.Uint64) return String
     with Post => Encode_Rune'Result'Length in 1 .. 4;

end Gada.Core.UTF8;
