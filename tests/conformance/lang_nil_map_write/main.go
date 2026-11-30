// A write to a nil map must panic ("assignment to entry in nil map",
// exit status 2); GADA's empty-container map lets it succeed silently.
package main

import "fmt"

func main() {
	var m map[int]int
	fmt.Println("len", len(m))
	m[1] = 2
	fmt.Println("unreached")
}
