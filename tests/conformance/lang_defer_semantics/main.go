// defer evaluates its arguments at the defer statement, runs only if the
// statement executed, and may use locals declared mid-body (review
// finding 8).
package main

import "fmt"

func f() {
	fmt.Println("a")
	x := 1
	defer fmt.Println("deferred", x)
	x = 2
	fmt.Println("x is", x)
}

func k(flag int) {
	x := 1
	if flag > 0 {
		defer fmt.Println("taken", x)
	} else {
		defer fmt.Println("other", x+10)
	}
	x = 2
	fmt.Println("k body", x)
}

func order() {
	defer fmt.Println("first registered")
	s := "mid"
	defer fmt.Println("second registered", s)
	s = "changed"
	if s == "nope" {
		defer fmt.Println("never")
	}
	fmt.Println("order body", s)
}

func handle() {
	if recover() != 0 {
		fmt.Println("recovered")
	}
}

func rescue() {
	defer handle()
	n := 3
	if n > 2 {
		panic(n)
	}
}

func main() {
	f()
	k(0)
	k(1)
	order()
	rescue()
	defer fmt.Println("main exit")
	fmt.Println("main body")
}
