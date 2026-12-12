// Regression: an alias of a struct type (`type PT = Point`) is Point in
// composite literals, declarations, results, and receivers.
package main

import "fmt"

type Point struct{ X, Y int }

type PT = Point

func (p Point) Sum() int { return p.X + p.Y }

func (p PT) Twice() int { return 2 * p.X }

type Shape interface {
	Sum() int
	Twice() int
}

func mk(x int) PT { return PT{X: x, Y: 1} }

func main() {
	a := PT{X: 3}
	var b PT = mk(4)
	var s Shape = a
	fmt.Println(a.X, b.X+b.Y, s.Sum(), s.Twice())
}
