// Regression: a panic recovered by a deferred callee inside a function
// other than main stops there; the function returns normally (with its
// named results as the deferred call left them, or zero results) and its
// caller carries on. Covers procedures, functions with unnamed and named
// results, multi-result functions (including one whose
// return half-assigned its results before the panic), methods and init funcs.
package main

import "fmt"

var state = 0

func rescue() {
	if recover() != 0 {
		state = 99
		fmt.Println("recovered")
	}
}

func risky() { panic(5) }

func setup() {
	defer rescue()
	risky()
	state = 1
}

func value() int {
	defer rescue()
	risky()
	return 7
}

var hold = 0

func fix() {
	if recover() != 0 {
		hold = 6
	}
}

func named() (n int) {
	n = 3
	defer fix()
	risky()
	n = 4
	return n
}

func pair() (int, int) {
	defer rescue()
	risky()
	return 1, 2
}

func boom() int { panic(4) }

// partial assigns its first unnamed result before boom panics; Go still
// returns zeros for both after the recover.
func partial() (int, int) {
	defer rescue()
	a := 9
	return a, boom()
}

type Runner interface{ run() int }

type Job struct{ k int }

func (j Job) run() int {
	defer rescue()
	risky()
	return j.k
}

var fromInit = 0

func init() {
	defer rescue()
	fromInit = 1
	risky()
	fromInit = 2
}

func main() {
	fmt.Println(fromInit)
	setup()
	state++
	fmt.Println(state)
	fmt.Println(value())
	fmt.Println(named())
	fmt.Println(hold)
	a, b := pair()
	fmt.Println(a, b)
	c, d := partial()
	fmt.Println(c, d)
	var w Runner = Job{k: 8}
	fmt.Println(w.run())
	fmt.Println(state)
}
