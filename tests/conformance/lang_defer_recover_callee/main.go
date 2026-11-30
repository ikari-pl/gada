// Regression: a panic raised in a callee is recovered by a call main
// deferred, so main's remaining defers run and the program exits 0.
package main

import "fmt"

func rescue() {
	if recover() != 0 {
		fmt.Println("recovered")
	}
}

func last() { fmt.Println("last") }

func work() {
	fmt.Println("work")
	panic(7)
}

func main() {
	defer last()
	defer rescue()
	work()
	fmt.Println("unreached")
}
