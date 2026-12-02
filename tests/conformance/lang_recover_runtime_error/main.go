// A runtime error (index out of range, integer divide by zero) is a
// panic that a deferred recover() stops; the function returns its zero
// result. Go prints 2, 0, 2, 0, done and exits 0.
package main

import "fmt"

func rescue() {
	if recover() == 99 {
		fmt.Println("never")
	}
}

func idx(s []int, i int) int {
	defer rescue()
	return s[i]
}

func div(a, b int) int {
	defer rescue()
	return a / b
}

func main() {
	s := []int{1, 2, 3}
	fmt.Println(idx(s, 1))
	fmt.Println(idx(s, 5))
	fmt.Println(div(6, 3))
	fmt.Println(div(1, 0))
	fmt.Println("done")
}
