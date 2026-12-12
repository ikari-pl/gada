// A package var of a struct type with methods (a tagged Ada type in
// Main_Types) initialised by a function call. The function's spec
// must precede the var, whose declaration freezes the tagged type
// (otherwise GNAT: "this primitive operation is declared too late";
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
