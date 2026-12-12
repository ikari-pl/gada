// lang_closure_elseif: an immediately-called function literal in an
// `else if` condition. Regression: the condition folded into `elsif`,
// where no declaration of the literal's subprogram can be placed, and
// the build stopped with an internal error.
package main

import "fmt"

func main() {
	x := 1
	if x > 100 {
		fmt.Println("no")
	} else if func() bool { x *= 3; return x > 2 }() {
		fmt.Println("elseif", x)
	}

	if x > 100 {
		fmt.Println("no")
	} else if x < 0 {
		fmt.Println("no")
	} else if func() bool { x += 10; return false }() {
		fmt.Println("never")
	} else if func(d int) bool { x += d; return true }(5) {
		fmt.Println("fourth", x)
	} else {
		fmt.Println("never")
	}
}
