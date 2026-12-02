--  Gada.Core.IO — minimal print surface for the GADA runtime.
--
--  This is the very first user-visible runtime primitive: a thin wrapper
--  over `Ada.Text_IO` that the transpiler emits for `fmt.Println` calls.
--
--  Phase 01 shipped only `Println (Text : String)` for the single-string
--  case. Phase 03 (multi-arg `fmt.Println`) adds the per-argument
--  building blocks `Print` (string and integer) plus `New_Line`, so the
--  compiler can lower `fmt.Println(a, b, …)` to a space-separated run of
--  `Print` calls terminated by `New_Line` — matching Go's variadic
--  `Println` spec. The typed variadic form (`Println (V : Any)`, Printf)
--  arrives with the reflection layer in a later phase.
--
--  Layering: `Gada.Core.IO` lives strictly in the *Core* layer (see
--  `AGENTS.md` §"The runtime is layered"), so it must not pull in
--  `Gada.Async` or `Gada.Reflect`. Standard-library `Ada.Text_IO` (and
--  `Ada.Strings.Fixed` for integer trimming) are the only dependencies,
--  plus `Gada.Core.Ints` for the Go integer kinds (ADR-0012).

with Gada.Core.Ints;

package Gada.Core.IO is

   procedure Print (Text : String);
   --  Write `Text` to the current default output with no trailing line
   --  terminator. The building block for one string operand of a
   --  multi-argument `fmt.Println`.

   procedure Print (Item : Integer);
   --  Write `Item`'s decimal representation with no trailing line
   --  terminator and — crucially — no leading space. Ada's
   --  `Integer'Image` (and the Ada 2022 `Item'Image` object form) both
   --  prepend a blank in the sign position for non-negative values; Go's
   --  `fmt.Println` prints bare digits, so this trims that blank.
   --  Negative values keep their `-` (there is no leading blank to
   --  trim).

   --  One overload per Go integer kind (docs/adr/0012): the decimal
   --  value with no leading blank, as Go's `fmt.Println` prints every
   --  integer type. The emitter types each operand, so an integer
   --  literal argument is qualified (`Gada.Core.Ints.Int'(5)`) and
   --  never ambiguous between these and Print (Integer).
   procedure Print (Item : Gada.Core.Ints.Int);
   procedure Print (Item : Gada.Core.Ints.Int8);
   procedure Print (Item : Gada.Core.Ints.Int16);
   procedure Print (Item : Gada.Core.Ints.Int32);
   procedure Print (Item : Gada.Core.Ints.Int64);
   procedure Print (Item : Gada.Core.Ints.Uint);
   procedure Print (Item : Gada.Core.Ints.Uint8);
   procedure Print (Item : Gada.Core.Ints.Uint16);
   procedure Print (Item : Gada.Core.Ints.Uint32);
   procedure Print (Item : Gada.Core.Ints.Uint64);
   procedure Print (Item : Gada.Core.Ints.Uintptr);

   --  The text the matching Print writes, as a String. fmt.Println
   --  evaluates every operand before printing any (an operand that
   --  panics prints nothing), so the compiler renders operands that
   --  can raise through these first, then prints the strings.
   function Image (Text : String) return String;
   function Image (Item : Integer) return String;
   function Image (Item : Gada.Core.Ints.Int) return String;
   function Image (Item : Gada.Core.Ints.Int8) return String;
   function Image (Item : Gada.Core.Ints.Int16) return String;
   function Image (Item : Gada.Core.Ints.Int32) return String;
   function Image (Item : Gada.Core.Ints.Int64) return String;
   function Image (Item : Gada.Core.Ints.Uint) return String;
   function Image (Item : Gada.Core.Ints.Uint8) return String;
   function Image (Item : Gada.Core.Ints.Uint16) return String;
   function Image (Item : Gada.Core.Ints.Uint32) return String;
   function Image (Item : Gada.Core.Ints.Uint64) return String;
   function Image (Item : Gada.Core.Ints.Uintptr) return String;

   procedure New_Line;
   --  Write a single line terminator (LF on Unix) to the current
   --  default output. Terminates a `fmt.Println` after its operands.

   procedure Println (Text : String);
   --  Write `Text` followed by a single line terminator. Equivalent to
   --  `Print (Text); New_Line;`. Retained as the direct lowering of the
   --  common single-string `fmt.Println(s)` and as a stable public API.

end Gada.Core.IO;
