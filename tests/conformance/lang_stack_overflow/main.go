// lang_stack_overflow: unbounded recursion is Go's fatal error "stack
// overflow": the program ends with exit 2 and runs no deferred call
// (g's rec never prints, and a recover() there could not stop it).
// GADA once ran the deferred calls as the Storage_Error unwound.
package main

import "fmt"

func f(n int) int { return f(n+1) + 1 }

func rec() { fmt.Println("deferred ran") }

func g() {
	defer rec()
	fmt.Println(f(0))
}

func main() {
	g()
	fmt.Println("after")
}
