// An unrecovered panic(v) ends the program with Go's exit status 2
// after the output printed so far; stderr starts with "panic: 3".
package main

import "fmt"

func boom(n int) {
	if n > 2 {
		panic(n)
	}
	fmt.Println("ok", n)
}

func main() {
	fmt.Println("start")
	boom(1)
	boom(3)
	fmt.Println("unreachable")
}
