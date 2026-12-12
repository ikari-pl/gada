// A defer in a loop body registers one deferred call per iteration,
// with that iteration's arguments, run LIFO at function exit.
package main

import "fmt"

func count(n int) {
	for i := range n {
		defer fmt.Println("deferred", i)
	}
	fmt.Println("body done")
}

func main() {
	count(3)
}
