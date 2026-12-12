// A main local that shadows a package-level function (first := ...)
// while a package var is initialised by a call to that function.
// Known failure: main's locals and the package functions share Main's
// declarative part, so the two Ada names conflict
// (roadmap/09-language-completeness.md, names item).
package main

import "fmt"

func first() int { return 4 }

var p = first()

func main() {
	first := 10
	fmt.Println(p + first)
}
