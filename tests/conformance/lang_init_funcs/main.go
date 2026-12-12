package main

import "fmt"

var g int = 1

// b depends on a through f, so InitOrder must put a first even
// though b is declared earlier.
var b = f()
var a = 10

var trace = ""

func f() int {
	trace = trace + "f"
	return a + 1
}

func init() {
	g++
	trace = trace + "1"
}

func init() {
	g = g * 10
	trace = trace + "2"
}

func main() {
	// main's leading defines read the vars after init has run.
	first := g
	fmt.Println(first)
	fmt.Println(g)
	fmt.Println(b)
	fmt.Println(trace)
}
