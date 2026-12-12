// recover() stops a panic only when called directly by the deferred
// function. Here the deferred rescue calls helper, which calls
// recover(): in Go that call does nothing, so the panic stays uncaught
// and the program exits 2 after "helper ran". GADA's Recover has no
// frame check, recovers, and f returns 0.
package main

import "fmt"

func helper() {
	if recover() == 99 {
		fmt.Println("never")
	}
	fmt.Println("helper ran")
}

func rescue() { helper() }

func f() int {
	defer rescue()
	panic(5)
}

func main() {
	fmt.Println(f())
	fmt.Println("after")
}
