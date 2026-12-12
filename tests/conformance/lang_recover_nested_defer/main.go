// recover() in a call deferred by a function that returns normally
// returns nil, even while an outer panic is unwinding: d runs as f's
// deferred call, x defers rescue and returns, so rescue was not invoked
// by the panic. Go prints "rescue sees <nil>" and exits 2 with
// "panic: 9"; GADA recovers 9 in rescue.
package main

import "fmt"

func rescue() {
	fmt.Println("rescue sees", recover())
}

func x() {
	defer rescue()
}

func d() {
	x()
}

func f() {
	defer d()
	panic(9)
}

func main() {
	f()
	fmt.Println("unreachable")
}
