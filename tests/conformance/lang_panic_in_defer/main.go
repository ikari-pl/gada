// A panic raised inside a deferred call (here while f returns normally)
// is an ordinary panic: g's deferred rescue recovers 6 and g returns its
// named result, still 0. Go prints "recovered 6" and 0.
package main

import "fmt"

func bad() { panic(6) }

func rescue() {
	fmt.Println("recovered", recover())
}

func f() int {
	defer bad()
	return 3
}

func g() (n int) {
	defer rescue()
	n = f()
	return n + 100
}

func main() {
	fmt.Println(g())
}
