---
type: adr
title: "ADR-0012: Go integers wrap through runtime-defined operators on distinct Ada types"
status: accepted
created: 2026-11-30
deciders: [ikari]
tags: [compiler, runtime, numerics, overflow, spark, semantics]
related:
  - "[[0008-spark-policy]]"
  - "[[0011-go-main-return-exit]]"
  - "[[roadmap/09-language-completeness]]"
  - "[[roadmap/11-verification-spark]]"
---

# ADR-0012: Go integers wrap through runtime-defined operators on distinct Ada types

> **Status: accepted (2026-11-30, owner).** Both points that needed an
> explicit owner call were accepted as proposed: `int`/`uint` are
> word-sized (decision 6), and `-mode=spark` keeps the types but makes
> signed overflow a proof obligation (decision 7). Implementation is the
> Phase 9 numeric-types item.

## Context

[[roadmap/09-language-completeness]] item *"ADR + numeric types:
sized/unsigned integers, `float32`, rune/char literals, overflow
semantics"* requires this record before any code lands. Go and Ada
disagree on almost every edge of integer arithmetic:

| Go (spec, "Arithmetic operators" / "Integer overflow")                              | Ada (predefined operators)                                  |
|--------------------------------------------------------------------------------------|-------------------------------------------------------------|
| Signed and unsigned `+ - *` and unary `-` wrap; nothing traps                         | Signed raises `Constraint_Error`; only modular types wrap   |
| `x / 0`, `x % 0` panic (`integer divide by zero`)                                     | `Constraint_Error` (division check)                         |
| `MinInt / -1 == MinInt`, `MinInt % -1 == 0`                                           | `'First / -1` overflows                                     |
| `%` truncates toward zero (`-7 % 2 == -1`)                                            | that is `rem`; `mod` floors (`-7 mod 2 = 1`)                |
| `x << n`, `x >> n` defined for every `n >= 0` (0 or sign-fill past the width); negative `n` panics | no shift operators; `Interfaces.Shift_*` on modular types only |
| `& \| ^ &^` and unary `^` on signed and unsigned                                      | `and or xor not` on modular types only                      |
| `T(x)` between integer types truncates / sign-extends, never panics                   | a type conversion range-checks                              |
| `int`/`uint` are 32 or 64 bits by target; `int` and `int64` are distinct types        | `Integer` is 32 bits on every GNAT target                   |

**What the emitter does today** (origin/main, measured 2026-11-30 on
arm64 macOS, GNAT 15.1.2): `ir.IntType` is the only integer type and
maps to Ada `Integer` at eight sites in `emit.go`; `translateBinOp`
passes `+ - * /` through and maps `%` to `mod`; the generated project
builds with `-gnat2022 -O0 -g` and default checks; every other integer
type is rejected in `translate.go` (`unsupportedBuiltinType`). A probe
program built with `gada build`:

```go
a := 0; b := 2; x := 2147483647
a = a - 7
fmt.Println(a % b)   // go run: -1            gada: 1
x = x + 1
fmt.Println(x)       // go run: 2147483648    gada: raised CONSTRAINT_ERROR : main.adb:13 overflow check failed
```

So the present behaviour is an accident of emission on three counts:
`int` is 32 bits, signed overflow traps, and `%` has the wrong sign
for negative operands. Forces in tension: Go fidelity (Pure Goal 1; "no
known silent breakage"), readable Ada that an Ada program can `with`
(Pure Goal 3), a SPARK path where "no integer overflow" is a real proof
(Pure Goal 4, [[roadmap/11-verification-spark]]), restricted runtimes
(Pure Goal 5), and the project preference for the more
Ravenscar/SPARK-friendly option.

## Decision

1. **Every Go integer type is a distinct Ada type declared in one new
   unit, `Gada.Core.Ints`** (`Pure`, `SPARK_Mode => On`, no body, no
   elaboration, no exceptions of its own, no heap or secondary stack —
   usable under Ravenscar/Jorvik and light runtimes unchanged).

   ```ada
   type Uint8  is new Interfaces.Unsigned_8;     --  byte
   type Uint16 is new Interfaces.Unsigned_16;
   type Uint32 is new Interfaces.Unsigned_32;
   type Uint64 is new Interfaces.Unsigned_64;
   type Uint    is mod 2 ** System.Word_Size;
   type Uintptr is mod System.Memory_Size;

   type Int8  is new Interfaces.Integer_8;
   type Int16 is new Interfaces.Integer_16;
   type Int32 is new Interfaces.Integer_32;      --  rune
   type Int64 is new Interfaces.Integer_64;
   type Int is range -2 ** (System.Word_Size - 1) .. 2 ** (System.Word_Size - 1) - 1
     with Size => System.Word_Size;
   ```

2. **Unsigned types are Ada modular types and use the predefined
   operators.** `+ - * / rem and or xor not` already have Go's
   semantics; nothing is overridden.

3. **Signed types are Ada signed range types whose arithmetic operators
   are overridden in `Gada.Core.Ints` to wrap.** The overrides compute
   in the same-width modular type and convert back with a pure
   arithmetic identity — no `Unchecked_Conversion`, no `pragma
   Suppress`, no compiler switch:

   ```ada
   function To_Bits (X : Int64) return Uint64 is (Uint64'Mod (X));
   function From_Bits (U : Uint64) return Int64 is
     (if U <= Uint64 (Int64'Last) then Int64 (U) else -Int64 (not U) - 1);

   overriding function "+" (L, R : Int64) return Int64 is
     (From_Bits (To_Bits (L) + To_Bits (R))) with Inline_Always;
   --  likewise binary "-", "*", unary "-"
   overriding function "/" (L, R : Int64) return Int64 is
     (if R = -1 then -L                       --  MinInt / -1 = MinInt
      else Int64 (Interfaces.Integer_64 (L) / Interfaces.Integer_64 (R)))
     with Inline_Always;
   overriding function "rem" (L, R : Int64) return Int64 is
     (if R = -1 then 0
      else Int64 (Interfaces.Integer_64 (L) rem Interfaces.Integer_64 (R)))
     with Inline_Always;
   function "and" (L, R : Int64) return Int64 is
     (From_Bits (To_Bits (L) and To_Bits (R))) with Inline_Always;
   --  likewise "or", "xor", "not"
   ```

   Comparisons, `'Image`, literals, ranges and array indexing stay
   predefined — a signed Go integer is an honest Ada signed integer.

4. **Emitted arithmetic is plain Ada operator syntax; Ada's overload
   resolution selects wrapping.** The emitter does not need the operand
   type to pick an operation.

   | Go                         | Emitted Ada                                                      |
   |----------------------------|------------------------------------------------------------------|
   | `a + b`, `a * b`, `-a`     | `A + B`, `A * B`, `-A`                                           |
   | `x += 1`                   | `X := @ + 1;`                                                    |
   | `a % b`                    | `A rem B` (never `mod`)                                          |
   | `a & b`, `a &^ b`, `^a`    | `A and B`, `A and not B`, `not A`                                |
   | `a << n`, `a >> n`         | `Shl (A, N)`, `Shr (A, N)` — one overload per type; `Shr` is arithmetic on signed types |
   | `int8(x)`, `uint32(x)`     | `To_Int8 (X)`, `To_Uint32 (X)` — truncating, never raising       |
   | value-preserving widening  | `Int64 (X)` — a plain conversion whose check cannot fail         |
   | untyped constant           | an Ada named number (`C : constant := 2 ** 40;`), exact as in Go |

   The emitter never emits `mod`, `**`, `abs`, `'Succ`, `'Pred` or a
   range-checked narrowing conversion for a Go integer value.

5. **Division by zero stays a check.** `Division_Check` is never
   suppressed; the `Constraint_Error` it raises is Go's runtime panic
   under [[0011-go-main-return-exit]] item 3. Shift counts are passed as
   `Natural`; a negative signed count raises (Go panics), and a count
   at or past the width yields 0 or the sign fill.

6. **[accepted] `int` and `uint` are word-sized** (`System.Word_Size`: 64
   bits on amd64/arm64, 32 on Cortex-M), matching Go's own rule, not
   Ada `Integer`. Runtime APIs that take `Integer`/`Natural`/`Positive`
   (slice lengths and indices, `Print`, `Hash_Integer`) keep their
   signatures; the emitter converts at the call, and the range check on
   an index conversion *is* Go's index-out-of-range panic.

7. **[accepted] `-mode=spark` keeps the types and swaps the signed
   operators for the predefined, checked ones**, so signed overflow
   becomes a proof obligation and `gnatprove` discharging it is the
   "no integer overflow" proof the README promises. A program proven
   free of overflow behaves identically under wrapping and checking,
   so this is not a second semantics. Because emitted code says only
   `A + B`, the switch is which package the generated unit `use`s
   (e.g. a sibling `Gada.Core.Ints.Strict`), not a different lowering.
   Unsigned types stay modular and wrap in both modes. The mechanism is
   Phase 11's to specify; this ADR only keeps it possible.

## Consequences

- **What now becomes easier.** Go's integer semantics hold at every
  optimization level and on every target without build switches. The
  emitter stays simple: operators are operators. Generated Ada reads
  as Ada, and an Ada caller of a transpiled package sees ordinary
  signed and modular types. Wrapping is cheaper than what is emitted
  today — at `-O2` the overridden `+`, `*`, unary `-` and `To_Int8`
  compile to one `add` / `mul` / `neg` / `sxtb`, where predefined
  checked `+` is `adds; bvs <raise>`. `Inline_Always` keeps that true
  at the `-O0` the project template uses. The whole unit is provable
  SPARK in principle (expression functions, no unchecked conversion).
- **What now becomes harder.** Expressions over signed types are no
  longer static, so the emitter folds constant expressions itself
  (`go/constant`) wherever Ada demands staticness: `case` choices,
  array bounds, representation clauses. `Gada.Core.Ints` must be
  written carefully: a helper used by an overriding operator must be
  declared *before* that operator, or it resolves to the override and
  recurses. Five signed widths times about ten operators is
  repetitive and falls under the 100% runtime coverage rule
  (table-driven AUnit tests against vectors produced by `go run`).
  The change is wide: sized type nodes in `ir`, the
  `unsupportedBuiltinType` list in `translate.go`, eight `"Integer"`
  sites in `emit.go`, `translateBinOp`, and `Int` overloads or call-site
  conversions for the 12 runtime specs that mention `Integer`. Moving
  `int` off `Integer` changes golden `.adb` files across
  `compiler/testdata`. A debugger shows a call frame for `+` at `-O0`
  only if `Inline_Always` is ever dropped.
- **What is now off-limits.** No `pragma Suppress` of overflow or
  division checks and no `-gnatp` / `-fwrapv` in generated projects as
  a way to obtain Go semantics. No mapping of a Go integer type to
  `Standard.Integer`, `Natural` or `Long_Long_Integer` in emitted code.
  No signed Go integer represented as a modular type. No emission of
  `mod` for `%`. A Go integer overflow that raises in a default-mode
  build is a bug, not a deviation to document.

## Alternatives considered

**A. Checked signed types, let overflow trap (today's behaviour).**
`X := X + 1;` on a range type; overflow is `Constraint_Error`, which
[[0011-go-main-return-exit]] turns into exit status 2. Cheapest and
the friendliest to `gnatprove`. Rejected as the default: it changes
the result of valid Go (hashes, PRNGs, checksums) into a crash, which is "broken in
subtle ways". It survives as the `-mode=spark` posture in item 7,
where a proof replaces the trap.

**B. Signed range types with overflow checks suppressed**
(`pragma Suppress (Overflow_Check)`, `-gnatp`, optionally `-fwrapv`).
Emitted code is identical to A. Rejected on evidence: with a check
suppressed, overflow is erroneous execution in Ada and GNAT exploits
it. Measured with `pragma Suppress (All_Checks)` on `Integer`:

```ada
function Bigger (X : Integer) return Boolean is (X + 1 > X) with No_Inline;
--  Bigger (Integer'Last) = TRUE at -O0, at -O2 and at -O2 -fwrapv.  Go: false.
--  1 / 0 = 0 silently on arm64 (no trap instruction).               Go: panic.
```

So the result is wrong even where the hardware would wrap, `-fwrapv`
does not rescue it, division by zero is lost on arm64, and
`Integer'First / -1` traps on x86 but not on arm64. `gnatprove`
ignores `Suppress`, so the proof story is A's anyway.

**C. Everything modular, signed types included.** `type Int64 is mod
2 ** 64;` wraps for free. Rejected: `<`, `/`, `rem`, `>>`, `'Image`
and every conversion on a "signed" value would need a helper instead,
which inverts the problem; Ada callers would see unsigned types for
Go's signed ones; negative literals become `16#FFFF…#`.

**D. Explicit helper calls at each site** (`Ints.Add (A, B)`,
`Ints.Mul (A, B)`). Same runtime bodies as the decision, no operator
subtleties, and constants could stay static. Rejected: the emitter
must know every operand's type to pick a helper, generated code is
unreadable (`Add (Mul (A, B), C)`), and the SPARK switch in item 7
would be a second lowering instead of a second `use` clause. It
remains the fallback if operator overriding hits a GNAT problem.

**E. Compute in a wider type and wrap back** (`Int32'Mod`-style via
`Long_Long_Integer`, or 128-bit `Long_Long_Long_Integer` for `int64`). Rejected:
needs 128-bit arithmetic for `int64 * int64`, which GNAT lacks on
32-bit targets, and is slower than the modular round trip for no gain.

**F. `Unchecked_Conversion` between signed and modular** instead of
the arithmetic `From_Bits`. Equivalent machine code; rejected because
the arithmetic form compiles to the same instruction and keeps the
unit free of a construct SPARK treats specially.

## Validation performed

A prototype of items 1–5 for `Int64`/`Int8`/`Uint64`/`Uint8` was
compiled with GNAT 15.1.2 (`-gnat2022 -O0 -g -gnatwa`, default
checks, `SPARK_Mode => On`, `Pure`) and run on arm64 macOS. Every
line matches `go run`:

```
max+1 = -9223372036854775808      min-1 = 9223372036854775807
-min = -9223372036854775808       max*max = 1
min/-1 = -9223372036854775808     min%-1 = 0
-7/2 = -3   -7%2 = -1             1/0 raised Constraint_Error
uint64 max+1 = 0                  uint8 250+10 = 4      0-1 = 18446744073709551615
1<<64 (uint64) = 0                1<<63 (int64) = -9223372036854775808   1<<64 = 0
-8>>1 = -4   -8>>70 = -1
int8(300) = 44   int8(-129) = 127   int8(200) = -56   uint8(-1) = 255
```

`-O2` assembly for the overridden operators was inspected (single
instruction each, as quoted above). The word-sized `Int`/`Uint`/
`Uintptr` declarations and an exact named number
(`2 ** 100 / 2 ** 90`) compile. **Not validated:** `gnatprove` is not
installed on this host, so the claim that `Gada.Core.Ints` proves and
that item 7 yields discharged overflow VCs is unverified; 32-bit and
big-endian targets were not built; float-to-integer conversion
(Go truncates and leaves out-of-range results implementation-defined;
Ada rounds and range-checks) is not settled here and needs its own
helper and decision when `float32` lands in the same roadmap item.

## Implementation notes (2026-12-01)

Recorded as the Phase 9 numeric-types sub-items landed; they refine
how the decision is realised, they do not change it.

- `Gada.Core.Ints` is not `Pure`: a child of a non-Pure parent cannot
  be, and `Gada.Core` has `Elaborate_Body` (the same limit
  `Gada.Core.Hash` documents). The unit has no body and no
  elaboration code, so the Ravenscar/light-runtime property holds.
- `Int` derives from a visible word-sized base `Word_Int`, so the
  overriding `/` and `rem` reach the predefined operators through a
  conversion exactly as the fixed-width kinds do through
  `Interfaces.Integer_N`.
- The truncating conversion to a signed kind is emitted as
  `To_<Kind> (U<Kind>'Mod (X))` and to an unsigned kind as
  `<Kind>'Mod (X)`: `'Mod` accepts any integer operand, so one
  `To_<Kind>` per signed kind replaces a function per (source,
  target) pair. Every conversion takes this form; the
  value-preserving plain conversion of decision 4 is an optimisation
  not yet applied.
- A literal equal to a signed kind's minimum is spelled
  `(-(N-1) - 1)`: the overridden unary minus is not static, so `-N`
  would range-check `N` in the kind and raise.
- Runtime boundaries (decision 6): stdlib calls carry each argument's
  Go parameter type (`ir.Call.ParamTypes`); a Go `int` argument is
  converted to `Integer`, an `int` out-result is received in an
  `Integer` temporary, and a single integer result of any kind is
  value-converted to its `Gada.Core.Ints` type. The conversion to
  `Integer` is right for indices, lengths and counts, where its range
  check is Go's own panic, and wrong for a port that carries an int
  *value*: `strconv.Itoa`/`Atoi` therefore take `Gada.Core.Ints.Int`
  itself (`emit.intValuePorts`), and a struct's integer fields marshal
  to JSON through `Long_Long_Integer`/`Uint64` encoders and unmarshal
  numbers above `int64` (a `K_Uint` token) into unsigned fields.
- `byte`/`uint8` stays Ada `Character` for now (it is `[]byte`'s
  storage element); its arithmetic runs in `Uint8` and converts at
  each end, and an integer constant go/types types as a byte
  (`var b byte = 250`, `b == 3`) is `Character'Val (N)`. Moving the
  scalar to `Uint8` is its own roadmap sub-item.
- A shift count carries its Go type (`ir.BinOp.CountType`): a byte
  count is `Character'Pos (N)`, an integer count is
  `Natural (T'Min (N, 64))`. Every count at or past the width shifts as
  64 does, so the cap keeps a count above `Natural'Last` from raising
  where Go yields 0 or the sign fill; a negative count still raises in
  the conversion, Go's panic.
- SPARK posture, still unproved (no `gnatprove` on the development
  host): `/` and `rem` on every signed kind carry `Pre => R /= 0`, so
  a division by zero is the caller's proof obligation rather than an
  unprovable check inside the unit (no GADA build enables assertions,
  so the aspect changes nothing at run time). `Word_Int` is visible
  only so `Int`'s operators can reach the predefined ones; its own
  operators check, so nothing should compute in it.
  `Gada.Core.UTF8.Encode_Rune` returns an unconstrained `String`, which
  needs the secondary stack: the light runtimes provide one, but a
  zero-footprint profile without it would need a fixed-size buffer
  form.
- Counting loops avoid `End - 1`: `for i := range n` iterates
  `1 .. n` and `for i := a; i < n; i++` is guarded by `a < n`
  unless `n` is a literal that cannot be its kind's minimum, since the
  wrapping `-` would turn an empty loop into a near-endless one (an
  unsigned `n` of 0, or a signed `n` of `T'First`).
