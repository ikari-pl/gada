package emit

import (
	"bytes"
	"strings"
	"testing"

	"github.com/gada-lang/gada/compiler/internal/ir"
)

// Unit tests for range loops and break/continue (range.go). The
// conformance cases lang_range_{slice,string,int,chan} check behaviour
// against `go run`; these pin the emitted shapes and every rejection.

func TestRangeSliceShape(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func main() {
	s := []int{1, 2}
	for i, v := range s {
		fmt.Println(i, v)
	}
	for range s {
	}
}`)
	wantInOrder(t, out,
		"Gada_Range_1 : constant Slices_Of_Int.Slice := S;",
		"for Gada_Index_1 in 0 .. Slices_Of_Int.Len (Gada_Range_1) - 1 loop",
		"I : Gada.Core.Ints.Int := Gada.Core.Ints.Int (Gada_Index_1);",
		"V : Gada.Core.Ints.Int := Slices_Of_Int.Element (Gada_Range_1, Gada_Index_1 + 1);",
		"end loop;",
		// `for range s` declares no iteration variables.
		"for Gada_Index_2 in 0 .. Slices_Of_Int.Len (Gada_Range_2) - 1 loop", "null;", "end loop;")
}

func TestRangeVectorSlices(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import (
	"fmt"
	"strings"
)
func main() {
	for i, w := range strings.Fields("a b") {
		fmt.Println(i, w)
	}
	var b []byte
	for _, c := range b {
		_ = c
	}
}`)
	wantInOrder(t, out,
		"with Ada.Strings.Unbounded;",
		"Gada_Range_1 : constant Gada.Std.Strings.String_Slice := Gada.Std.Strings.Fields (\"a b\");",
		"for Gada_Index_1 in 0 .. Integer (Gada.Std.Strings.String_Vectors.Length (Gada_Range_1)) - 1 loop",
		"W : Ada.Strings.Unbounded.Unbounded_String := Gada.Std.Strings.String_Vectors.Element (Gada_Range_1, Gada_Index_1 + 1);",
		"Print (Ada.Strings.Unbounded.To_String (W));",
		"Gada_Range_2 : constant Gada.Std.Bytes.Byte_Slice := B;",
		"Integer (Gada.Std.Bytes.Byte_Vectors.Length (Gada_Range_2)) - 1 loop",
		"C : Character := Gada.Std.Bytes.Byte_Vectors.Element (Gada_Range_2, Gada_Index_2 + 1);")
}

func TestRangeStringShape(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func main() {
	for i, r := range "hé" {
		fmt.Println(i, r)
	}
}`)
	wantInOrder(t, out,
		"with Gada.Core.UTF8;",
		"Gada_Str_1 : constant String := \"hé\";",
		"Gada_Offset_1 : Natural := 0;",
		"while Gada_Offset_1 < Gada_Str_1'Length loop",
		"Gada.Core.UTF8.Decode_Rune (Gada_Str_1, Gada_Str_1'First + Gada_Offset_1, Gada_Rune_1, Gada_Width_1);",
		"I : Gada.Core.Ints.Int := Gada.Core.Ints.Int (Gada_Offset_1);",
		"R : Gada.Core.Ints.Int32 := Gada.Core.Ints.Int32 (Gada_Rune_1);",
		"Gada_Offset_1 := Gada_Offset_1 + Gada_Width_1;",
		"end loop;")
}

func TestRangeIntAndChanShapes(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func main() {
	for i := range 3 {
		fmt.Println(i)
	}
	c := make(chan int, 1)
	close(c)
	for v := range c {
		fmt.Println(v)
	}
}`)
	wantInOrder(t, out,
		"Gada_Count_1 : constant Gada.Core.Ints.Int := 3;",
		"for Gada_Index_1 in 1 .. Gada_Count_1 loop",
		"I : Gada.Core.Ints.Int := Gada_Index_1 - 1;",
		"Gada_Chan_2 : constant Channels_Of_Int.Channel := C;",
		"Gada_Value_2 : Gada.Core.Ints.Int;",
		"Gada_OK_2 : Boolean;",
		"Channels_Of_Int.Receive (Gada_Chan_2, Gada_Value_2, Gada_OK_2);",
		"exit when not Gada_OK_2;",
		"V : Gada.Core.Ints.Int := Gada_Value_2;")
}

// TestRangeAssignForms: the `=` form assigns existing variables (and
// converts a vector's Unbounded_String element for a String target).
func TestRangeAssignForms(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import (
	"fmt"
	"strings"
)
func show(w string) { fmt.Println(w) }
func main() {
	k := 0
	for k = range 4 {
	}
	var w string
	for k, w = range strings.Fields("x y") {
	}
	fmt.Println(k, w)
}`)
	wantInOrder(t, out,
		"for Gada_Index_1 in 1 .. Gada_Count_1 loop", "K := Gada_Index_1 - 1;",
		"K := Gada.Core.Ints.Int (Gada_Index_2);", "W := Gada.Std.Strings.String_Vectors.Element (Gada_Range_2, Gada_Index_2 + 1);")
	// A non-unbounded String target (a parameter) gets To_String.
	pkg := wrapPkg(&ir.Function{
		Name:   "f",
		Params: []*ir.Param{{Name: "w", Type: &ir.StringType{}}, {Name: "s", Type: &ir.SliceType{Elem: &ir.StringType{}}}},
		Body:   []ir.Stmt{&ir.RangeStmt{ValueName: "w", X: idn("s")}},
	})
	var buf bytes.Buffer
	if err := Package(pkg, &buf); err != nil {
		t.Fatalf("emit: %v", err)
	}
	wantInOrder(t, buf.String(), "W := Ada.Strings.Unbounded.To_String (Gada.Std.Strings.String_Vectors.Element (Gada_Range_1, Gada_Index_1 + 1));")
}

// TestRangeScopedBindings: a range variable's type does not leak past
// the loop to a same-named variable of another type.
func TestRangeScopedBindings(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import (
	"fmt"
	"strings"
)
func main() {
	w := 5
	for _, w := range strings.Fields("a") {
		fmt.Println(w)
	}
	fmt.Println(w)
}`)
	wantInOrder(t, out, "Print (Ada.Strings.Unbounded.To_String (W));", "end loop;", "Print (W);")
}

func TestBreakContinueShapes(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "fmt"
func main() {
	for i := range 5 {
		if i == 1 {
			continue
		}
		if i == 3 {
			break
		}
		fmt.Println(i)
	}
	for {
		break
	}
	for i := 0; i < 3; i++ {
		continue
	}
	for range "ab" {
		continue
	}
}`)
	wantInOrder(t, out,
		"Gada_Loop_1 : for Gada_Index_1 in 1 .. Gada_Count_1 loop",
		"goto Gada_Continue_1;", "exit Gada_Loop_1;", "<<Gada_Continue_1>>", "end loop Gada_Loop_1;",
		"Gada_Loop_2 : loop", "exit Gada_Loop_2;", "end loop Gada_Loop_2;",
		"for I in Gada.Core.Ints.Int range 0 .. 3 - 1 loop", "goto Gada_Continue_3;", "<<Gada_Continue_3>>", "end loop;",
		"goto Gada_Continue_4;", "<<Gada_Continue_4>>", "Gada_Offset_2 := Gada_Offset_2 + Gada_Width_2;")
}

// TestContinueThroughSwitch: continue inside a type switch or select
// still targets the loop; the switch's own break is not counted as a
// loop break.
func TestContinueThroughSwitch(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
type S interface{ M() }
type T struct{}
func (T) M() {}
func main() {
	var x S = T{}
	c := make(chan int, 1)
	for range 2 {
		switch x.(type) {
		case T:
			continue
		}
		select {
		case <-c:
			continue
		default:
		}
	}
}`)
	if !strings.Contains(out, "goto Gada_Continue_1;") || strings.Contains(out, "Gada_Loop_1 :") {
		t.Fatalf("want a continue label and no loop name:\n%s", out)
	}
}

func TestRangeEmitErrors(t *testing.T) {
	t.Parallel()
	intMap := &ir.MapType{Key: &ir.IntType{}, Value: &ir.IntType{}}
	cases := []struct {
		name string
		body []ir.Stmt
		want string
	}{
		{"map not an ident", []ir.Stmt{&ir.RangeStmt{X: &ir.MapLit{Key: &ir.IntType{}, Value: &ir.IntType{}}, XType: intMap}},
			"range over a map needs a map variable"},
		{"map bad key", []ir.Stmt{&ir.RangeStmt{X: idn("m"), XType: &ir.MapType{Key: &ir.StringType{}, Value: &ir.IntType{}}}},
			"map keys of type string"},
		{"unsupported type", []ir.Stmt{&ir.RangeStmt{X: idn("x"), XType: &ir.BoolType{}}},
			"range over *ir.BoolType is not supported"},
		{"slice bad elem", []ir.Stmt{&ir.RangeStmt{X: idn("x"), XType: &ir.SliceType{Elem: &ir.ErrorType{}}}},
			"unsupported slice element type"},
		{"int two vars", []ir.Stmt{&ir.RangeStmt{KeyName: "i", ValueName: "j", Define: true, X: litInt("3"), XType: &ir.IntType{}}},
			"range over an integer permits only one iteration variable"},
		{"chan two vars", []ir.Stmt{&ir.RangeStmt{KeyName: "i", ValueName: "j", Define: true, X: idn("c"), XType: &ir.ChanType{Elem: &ir.IntType{}}}},
			"range over a channel permits only one iteration variable"},
		{"chan bad elem", []ir.Stmt{&ir.RangeStmt{X: idn("c"), XType: &ir.ChanType{Elem: &ir.ErrorType{}}}},
			"unsupported slice element type"},
		{"labelled break", []ir.Stmt{&ir.For{Body: []ir.Stmt{&ir.Branch{Tok: "break", Label: "L"}}}},
			"labelled break is not supported yet"},
		{"break outside loop", []ir.Stmt{&ir.Branch{Tok: "break"}},
			"break outside a loop"},
		{"break in select", []ir.Stmt{&ir.For{Body: []ir.Stmt{&ir.SelectStmt{Cases: []*ir.SelectCase{
			{Kind: ir.SelectCaseDefault, Body: []ir.Stmt{&ir.Branch{Tok: "break"}}},
			{Kind: ir.SelectCaseRecv, Chan: idn("c")}}}}}},
			"break out of a select or type switch"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pkg := wrapPkg(&ir.Function{
				Name:   "f",
				Params: []*ir.Param{{Name: "c", Type: &ir.ChanType{Elem: &ir.IntType{}}}},
				Body:   tc.body,
			})
			var buf bytes.Buffer
			err := Package(pkg, &buf)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

// TestRangeTimeChan: `for range time.Tick(d)`-style channels ride the
// Boolean-element Time_Channels; binding the value is rejected.
func TestRangeTimeChan(t *testing.T) {
	t.Parallel()
	out := mustGoToAda(t, `package main
import "time"
func main() {
	c := time.After(time.Millisecond)
	for range c {
		break
	}
}`)
	wantInOrder(t, out, "Gada_Chan_1 : constant Gada.Std.Time.Time_Channels.Channel := C;", "Gada_Value_1 : Boolean;")
	_, err := goToAda(t, `package main
import "time"
func main() {
	for v := range time.After(time.Millisecond) {
		_ = v
	}
}`)
	if err == nil || !strings.Contains(err.Error(), "chan time.Time is not supported") {
		t.Fatalf("err = %v", err)
	}
}
