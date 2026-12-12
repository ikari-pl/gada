// Regression: main's deferred calls run before an escaping runtime
// error ends the program with Go's exit status 2.
package main

import "fmt"

func bye() { fmt.Println("bye") }

func main() {
	defer bye()
	fmt.Println("start")
	x := 0
	y := 10 / x
	fmt.Println(y)
}
