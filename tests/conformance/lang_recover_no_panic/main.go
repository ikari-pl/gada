// recover() with no panic in flight returns nil. Go prints "<nil>", and
// `recover() != 0` is true for nil, so count is incremented on every
// call (40), not only on the 20 that panicked. GADA returns the payload
// default 0.
package main

import "fmt"

var count = 0

func rescue() {
	if recover() != 0 {
		count++
	}
}

func f(i int) int {
	defer rescue()
	if i%2 == 0 {
		panic(i + 1)
	}
	return i
}

func main() {
	fmt.Println(recover())
	sum := 0
	for i := 0; i < 40; i++ {
		sum += f(i)
	}
	fmt.Println(sum, count)
}
