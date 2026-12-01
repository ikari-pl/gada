// lang_sign_operand: a unary minus (or plus) as an operand of a binary
// operator. Ada needs parentheses around it (`A / -B` does not parse)
// and reads `-A / B` as `-(A / B)`, which differs from Go's `(-A) / B`
// when A is the minimum of its kind: the negation wraps, the quotient
// does not.
package main

import "fmt"

func main() {
	a := -7
	b := 2
	fmt.Println(a/-b, a%-b, a*-b, a - -b, a + +b)
	m := -9223372036854775807 - 1
	fmt.Println(-m/2, -m%3, - -a, ^-a)
	var s int8 = -128
	var two int8 = 2
	fmt.Println(-s/two, -s/-two)
}
