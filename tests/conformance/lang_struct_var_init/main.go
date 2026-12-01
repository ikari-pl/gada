// A package var of a struct type with methods (a tagged Ada type in
// Main_Types) initialised by a function call. Known failure: the var's
// declaration freezes the type before the function returning it is
// declared ("this primitive operation is declared too late";
// roadmap/09-language-completeness.md, methods item).
package main

import "fmt"

type Point struct{ X, Y int }

func (p Point) Sum() int { return p.X + p.Y }

type Summer interface{ Sum() int }

func origin() Point { return Point{X: 1, Y: 2} }

var o = origin()

func main() {
	var s Summer = o
	fmt.Println(s.Sum())
}
