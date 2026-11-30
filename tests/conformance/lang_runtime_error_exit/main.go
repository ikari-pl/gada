// A runtime error (an index out of range) that nothing recovers ends
// the program with Go's exit status 2, not GNAT's last-chance status 1;
// stderr starts with "panic: runtime error: ".
package main

import "fmt"

func main() {
	a := []int{1}
	i := 3
	fmt.Println("before")
	fmt.Println(a[i])
	fmt.Println("unreachable")
}
