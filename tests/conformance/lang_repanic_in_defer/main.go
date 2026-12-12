// A deferred call that recovers one panic and raises another: the new
// panic unwinds to f, whose deferred outer recovers it. Go prints
// "first 10", "outer got 20", 0 and "done", exit 0.
package main

import "fmt"

func repanic() {
	fmt.Println("first", recover())
	panic(20)
}

func outer() {
	fmt.Println("outer got", recover())
}

func inner() {
	defer repanic()
	panic(10)
}

func f() int {
	defer outer()
	inner()
	return 1
}

func main() {
	fmt.Println(f())
	fmt.Println("done")
}
