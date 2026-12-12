// A recovered panic, in a callee or in main itself, leaves the exit
// status at 0.
package main

import "fmt"

func rescue() {
	if recover() != 0 {
		fmt.Println("recovered")
	}
}

func work() {
	defer rescue()
	fmt.Println("work")
	panic(7)
}

func main() {
	defer rescue()
	work()
	fmt.Println("after")
	panic(9)
}
