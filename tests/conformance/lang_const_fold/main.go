// Constant expressions are folded from go/types' exact values (review
// finding 6): an intermediate wider than GADA's int (1 << 40) never
// reaches run time when the result fits.
package main

import "fmt"

const Big = 1 << 40

const (
	KB = 1 << (10 * (iota + 1))
	MB
)

func main() {
	n := Big >> 38
	fmt.Println(n)
	fmt.Println(Big/MB, MB/KB)
	f := 1.5 + 2
	var g float64 = 1 << 3
	if f == 3.5 && g == 8.0 {
		fmt.Println("floats folded")
	}
	s := "con" + "cat"
	fmt.Println(s)
	k := -(2 + 3) * 4
	fmt.Println(k, len("abc")*2)
	if 3 > 2 {
		fmt.Println("folded")
	}
}
