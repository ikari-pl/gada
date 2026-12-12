// Regression: a conversion through a type alias (U(x) with
// `type U = uint64`) lowers to a conversion to the alias's target kind,
// not to the undefined alias name.
package main

import "fmt"

type U = uint64

type I8 = int8

type U32 = uint32

func main() {
	x := 300
	y := U(x)
	fmt.Println(y * 3)
	fmt.Println(I8(x))
	i := -1
	fmt.Println(U32(i))
}
