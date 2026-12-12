// Go's package-level functions have no declaration order: a function
// may call another declared later in the file, two functions may call
// each other, and a package var may be initialised by a call to a
// function declared below it.
package main

import "fmt"

var start = twice(4)

func g() int { return h() + 1 }

func isEven(n int) bool {
	if n == 0 {
		return true
	}
	return isOdd(n - 1)
}

func isOdd(n int) bool {
	if n == 0 {
		return false
	}
	return isEven(n - 1)
}

func report(n int) {
	if isEven(n) {
		fmt.Println(n, "even")
	} else {
		fmt.Println(n, "odd")
	}
}

func main() {
	fmt.Println(g())
	report(7)
	report(10)
	fmt.Println(start)
}

func h() int { return 2 }

func twice(n int) int { return n * h() }
