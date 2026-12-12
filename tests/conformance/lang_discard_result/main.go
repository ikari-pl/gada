// A call statement discards a single result: a package function, a
// function whose deferred literal recovers and re-panics, a bound
// literal and an immediately called literal. Each call still runs for
// its side effects.
package main

import "fmt"

var n int

func bump() int {
	n++
	return n
}

func inner() (k int) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Println("inner got", r, k)
			panic("again")
		}
	}()
	k = 7
	panic("first")
}

func outer() (msg string) {
	defer func() {
		if r := recover(); r != nil {
			msg = "outer got " + r.(string)
		}
	}()
	inner()
	return "unreached"
}

func main() {
	bump()
	bump()
	fmt.Println(n)
	fmt.Println(outer())
	twice := func() int {
		n *= 2
		return n
	}
	twice()
	func() string {
		n += 3
		return "dropped"
	}()
	fmt.Println(n)
}
