// A for-init that shadows the variable it reads (`for y := y; …`)
// starts from the outer y; the loop's own y is what the condition, the
// post statement and the body see, and the outer y is untouched.
package main

import "fmt"

func main() {
	y := 2
	for y := y; y < 5; y++ {
		fmt.Println("for", y)
	}
	fmt.Println("y", y)

	n := 3
	total := 0
	for n := n * 2; n < 9; n++ {
		total = total + n
		if n == 7 {
			continue
		}
		fmt.Println("n", n, total)
	}
	fmt.Println("n", n, "total", total)

	k := 1
	for i := 0; i < 2; i++ {
		for k := k + i; k < 3; k++ {
			fmt.Println("i k", i, k)
		}
	}
	fmt.Println("k", k)
}
