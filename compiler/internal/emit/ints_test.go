package emit

import (
	"strings"
	"testing"
)

// TestEmitIntIsGadaCoreInts pins ADR-0012's lowering of Go int: the
// type is Gada.Core.Ints.Int, an untyped constant passed to an
// overloaded Print or shifted by a variable count is qualified so it
// resolves, shift counts become Natural, and a Go int crossing into a
// stdlib port (which takes Ada Integer) is converted at the call.
func TestEmitIntIsGadaCoreInts(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import (
	"fmt"
	"strings"
)
func main() {
	n := 3
	one := 1
	fmt.Println(5, one<<n, 1<<n, one>>2)
	fmt.Println(strings.Repeat("ab", n), strings.Index("abc", "c"))
	bs := []byte("ab")
	bs[0] &^= 32
	fmt.Println(string(bs))
}`)
	wantInOrder(t, out,
		"with Gada.Core.Ints; use Gada.Core.Ints;",
		"N : Gada.Core.Ints.Int := 3;",
		"Gada_Arg_1 : constant String := Gada.Core.IO.Image (Gada.Core.Ints.Int'(5));",
		// A shift by a signed count can raise: operands render first.
		"Gada_Arg_2 : constant String := Gada.Core.IO.Image (Gada.Core.Ints.Shl (One, Gada.Core.Ints.Shift_Count (N)));",
		"Gada_Arg_3 : constant String := Gada.Core.IO.Image (Gada.Core.Ints.Shl (Gada.Core.Ints.Int'(1), Gada.Core.Ints.Shift_Count (N)));",
		"Gada_Arg_4 : constant String := Gada.Core.IO.Image (Gada.Core.Ints.Shr (One, 2));",
		`Gada_Arg_1 : constant String := Gada.Core.IO.Image (Gada.Std.Strings.Repeat ("ab", Integer (N)));`,
		`Gada_Arg_2 : constant String := Gada.Core.IO.Image (Gada.Core.Ints.Int (Gada.Std.Strings.Index ("abc", "c")));`,
		"and not 32")
}

// TestEmitIntHelpers covers the literal/non-literal split the boundary
// helpers make: a decimal literal needs no conversion.
func TestEmitIntHelpers(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ in, want string }{
		{"3", "3"}, {"N", "Natural (N)"}, {"(-1)", "Natural ((-1))"},
	} {
		if got := shiftCount(tc.in, nil); got != tc.want {
			t.Errorf("shiftCount(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if isDecimalLit("") || isDecimalLit("-1") || !isDecimalLit("42") {
		t.Error("isDecimalLit misclassifies")
	}
	if got := rtIndex("I"); got != "Integer (I) + 1" {
		t.Errorf("rtIndex(I) = %q", got)
	}
	if got := rtIndex("0"); got != "0 + 1" {
		t.Errorf("rtIndex(0) = %q", got)
	}
	if adaOfBase("Boolean") != "Boolean" || adaOfBase("Int") != adaInt {
		t.Error("adaOfBase")
	}
	if strings.Contains(adaInt, "Integer") {
		t.Error("Go int must not map to Ada Integer (ADR-0012)")
	}
}

// TestEmitSizedIntKinds pins the sized and unsigned kinds: each is its
// own Gada.Core.Ints type, a typed constant keeps its kind through a
// define, a minimum-value literal is spelled so it never raises, and
// an unsigned counting loop is guarded against `End - 1` wrapping.
func TestEmitSizedIntKinds(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
type P struct{ A int16 }
func main() {
	var a int8 = -128
	b := int64(-9223372036854775808)
	var u uint = 7
	xs := []uint32{1, 2}
	var n uint16
	for i := uint16(0); i < n; i++ {
		fmt.Println(i)
	}
	for j := range u {
		fmt.Println(j)
	}
	pv := P{A: 1}
	fmt.Println(a, b, u, xs[0], pv.A, uint64(1)<<n)
}`)
	wantInOrder(t, out,
		"A : Gada.Core.Ints.Int16;",
		"package Slices_Of_Uint32 is new Gada.Core.Slices (Element_Type => Gada.Core.Ints.Uint32);",
		"A : Gada.Core.Ints.Int8 := (-127 - 1);",
		"B : Gada.Core.Ints.Int64 := (-9223372036854775807 - 1);",
		"U : Gada.Core.Ints.Uint := 7;",
		"if 0 < N then",
		"for I in Gada.Core.Ints.Uint16 range 0 .. N - 1 loop",
		"end if;",
		"Gada_Count_1 : constant Gada.Core.Ints.Uint := U;",
		"Gada.Core.Ints.Shl (Gada.Core.Ints.Uint64'(1), Natural (Gada.Core.Ints.Uint16'Min (N, 64)))")
}

// TestEmitIntConversions pins ADR-0012's conversion table: unsigned
// targets keep the low bits with 'Mod, signed targets read them back
// with To_<Kind>, the same kind is the operand itself, and bytes go
// through Character'Pos / Character'Val.
func TestEmitIntConversions(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func main() {
	x := 300
	var y int64 = 5
	bs := []byte("a")
	fmt.Println(int8(x), uint32(x), int(x), int64(x+1), float64(y) > 1)
	fmt.Println(int(bs[0]))
	bs[0] = byte(x)
}`)
	wantInOrder(t, out,
		"Gada.Core.Ints.To_Int8 (Gada.Core.Ints.Uint8'Mod (X))",
		"Gada.Core.Ints.Uint32'Mod (X)",
		"Print (X);",
		"Gada.Core.Ints.To_Int64 (Gada.Core.Ints.Uint64'Mod ((X + 1)))",
		"Long_Float (Y) > 1.0",
		"Gada.Core.Ints.To_Int (Gada.Core.Ints.Uint'Mod (Character'Pos (Gada.Std.Bytes.Byte_Vectors.Element (Bs, 0 + 1))))",
		"Character'Val (Gada.Core.Ints.Uint8'Mod (X))")
}

// TestEmitConvertRejects: conversions the item does not lower fail
// loudly instead of miscompiling.
func TestEmitConvertRejects(t *testing.T) {
	t.Parallel()
	_, err := goToAda(t, `package main
import "fmt"
func main() {
	f := 2.5
	fmt.Println(int(f))
}`)
	if err == nil || !strings.Contains(err.Error(), "float64") {
		t.Fatalf("float64 -> int: err = %v, want a float64 conversion error", err)
	}
	_, err = goToAda(t, `package main
func main() {
	m := map[int8]int{}
	_ = m
}`)
	if err == nil || !strings.Contains(err.Error(), "int8") {
		t.Fatalf("map[int8]: err = %v, want an int8 key error", err)
	}
}

// TestEmitRuneLiterals: a rune literal is an integer literal, a byte
// context makes it a Character, and string(r) encodes UTF-8 through
// Gada.Core.UTF8.Encode_Rune (signed and unsigned operands).
func TestEmitRuneLiterals(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func main() {
	r := 'é'
	var u uint32 = 65
	bs := []byte("a")
	if bs[0] == 'a' {
		fmt.Println(string(r), string(u), string(bs[0]))
	}
}`)
	wantInOrder(t, out,
		"with Gada.Core.UTF8;",
		"R : Gada.Core.Ints.Int32 := 233;",
		"= Character'Val (97)",
		"Gada.Core.UTF8.Encode_Rune (Gada.Core.Ints.Int64 (R))",
		"Gada.Core.UTF8.Encode_Rune (Gada.Core.Ints.Uint64 (U))",
		"Gada.Core.UTF8.Encode_Rune (Gada.Core.Ints.Int64 (Character'Pos (")
}

// TestEmitSignOperandParenthesised pins the parentheses around a unary
// `-`/`+` operand: Ada rejects `A / -B`, reads `-A / B` as `-(A / B)`
// (wrong for the minimum of a kind), and `- -A` would open a comment.
func TestEmitSignOperandParenthesised(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func main() {
	a := -7
	b := 2
	fmt.Println(a/-b, -a/b, - -a, ^-a, a / +b)
}`)
	// The divisions can raise, so the operands render before printing.
	wantInOrder(t, out,
		"Gada_Arg_1 : constant String := Gada.Core.IO.Image (A / (-B));",
		"Gada_Arg_2 : constant String := Gada.Core.IO.Image ((-A) / B);",
		"Gada_Arg_3 : constant String := Gada.Core.IO.Image (-(-A));",
		"Gada_Arg_4 : constant String := Gada.Core.IO.Image (not (-A));",
		"Gada_Arg_5 : constant String := Gada.Core.IO.Image (A / (+B));")
}

// TestEmitSignedLoopGuard pins the guard on a signed counting loop:
// `End - 1` wraps when End is the kind's minimum, so only a
// non-negative literal End (never the minimum) goes unguarded.
func TestEmitSignedLoopGuard(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func main() {
	var e int8 = -128
	for i := int8(0); i < e; i++ {
		fmt.Println(i)
	}
	for j := 0; j < -5; j++ {
		fmt.Println(j)
	}
	for k := 0; k < 0; k++ {
		fmt.Println(k)
	}
	for m := uint(0); m < 0; m++ {
		fmt.Println(m)
	}
}`)
	wantInOrder(t, out,
		"if 0 < E then",
		"for I in Gada.Core.Ints.Int8 range 0 .. E - 1 loop",
		"if 0 < (-5) then",
		"for K in Gada.Core.Ints.Int range 0 .. 0 - 1 loop",
		"if 0 < 0 then",
		"for M in Gada.Core.Ints.Uint range 0 .. 0 - 1 loop")
	if strings.Contains(out, "if 0 < 0 then\n         for K") {
		t.Error("a signed loop with a literal 0 end needs no guard")
	}
}

// TestEmitTypedConstPrintKeepsKind pins that a folded typed constant
// printed by fmt.Println is qualified by its own kind, not Go int's: a
// uint64 constant above MaxInt64 must not be read as Int.
func TestEmitTypedConstPrintKeepsKind(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func main() {
	const cu uint64 = 1<<64 - 1
	const r rune = 'x'
	fmt.Println(cu, uint32(4294967295), r, 7)
}`)
	wantInOrder(t, out,
		"Print (Gada.Core.Ints.Uint64'(18446744073709551615));",
		"Print (Gada.Core.Ints.Uint32'(4294967295));",
		"Print (Gada.Core.Ints.Int32'(120));",
		"Print (Gada.Core.Ints.Int'(7));")
}

// TestEmitByteScalarsAndShiftCounts pins the byte-context literal
// (`var b byte = 250` declares a Character, not a Go int) and the
// shift count by its Go type: a byte count is its Character'Pos, an
// integer count is capped at 64 so a huge count shifts everything out
// instead of raising in the Natural conversion.
func TestEmitByteScalarsAndShiftCounts(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func main() {
	var b byte = 250
	b += 10
	bs := []byte("ab")
	c := bs[0]
	x := 1
	var n uint64 = 1 << 40
	fmt.Println(b, x<<(c-'a'+2), x<<n, x>>c)
	x <<= n
	fmt.Println(x)
}`)
	wantInOrder(t, out,
		"B : Character := Character'Val (250);",
		"B := Character'Val (Gada.Core.Ints.Uint8'Pos (Gada.Core.Ints.Uint8 (Character'Pos (B)) + 10));",
		"Character'Pos (Character'Val (",
		"Natural (Gada.Core.Ints.Uint64'Min (N, 64))",
		"Gada.Core.Ints.Shr (X, Character'Pos (C))",
		"X := Gada.Core.Ints.Shl (X, Natural (Gada.Core.Ints.Uint64'Min (N, 64)));")
}

// TestEmitIntValuePorts pins the split ADR-0012 decision 6 makes at
// the stdlib boundary. strconv.Itoa/Atoi carry int values, so their
// ports take Gada.Core.Ints.Int directly (no Integer conversion that
// would raise for 1 << 40); a port whose int result is a length or a
// count (binary.Uvarint's n) still receives it in an Integer temporary.
func TestEmitIntValuePorts(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import (
	"encoding/binary"
	"fmt"
	"strconv"
)
func main() {
	big := 1 << 40
	s := strconv.Itoa(big)
	n, err := strconv.Atoi(s)
	v, k := binary.Uvarint([]byte("x"))
	fmt.Println(s, n, err == nil, v, k)
}`)
	wantInOrder(t, out,
		"Gada.Std.Strconv.Itoa (Big)",
		"Gada.Std.Strconv.Atoi (Ada.Strings.Unbounded.To_String (S), N, Err);",
		"Gada_Rt_Int_2 : Integer;",
		"K := Gada.Core.Ints.Int (Gada_Rt_Int_2);")
	if strings.Contains(out, "Itoa (Integer (") {
		t.Error("Itoa's argument must not be narrowed to Integer")
	}
}
