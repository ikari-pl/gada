// Ada identifiers are case-insensitive: Go's X and x would be one Ada
// name, and the inner x would hide the outer X that its initialiser and
// the Println read. GADA rejects the program with a diagnostic naming
// both Go names and their positions instead of printing "2 2"
// (docs/imperfections.md, "Go names that differ only in case collide in
// Ada"); listed in KNOWN_FAILURES at stage build until the emitter
// renames one side.
package main

import "fmt"

func main() {
	X := 1
	if X > 0 {
		x := X + 1
		fmt.Println(x, X)
	}
	fmt.Println(X)
}
