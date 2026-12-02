// lang_short_circuit: && and || evaluate their right operand only when
// the left one does not decide the result. Regression: they were
// emitted as Ada's non-short-circuit `and` / `or`.
package main

import "fmt"

var calls = 0

func bump() bool {
	calls += 1000
	return true
}

func main() {
	// A side-effecting function call on the right.
	if calls > 100 && bump() {
		fmt.Println("never")
	}
	if calls == 0 || bump() {
		fmt.Println("or skipped right")
	}
	fmt.Println(calls)

	// An immediately-called literal on the right.
	x := 1
	if x > 0 && func() bool { x++; return true }() {
		fmt.Println("t", x)
	}
	if x > 100 && func() bool { x += 1000; return true }() {
		fmt.Println("never")
	}
	if x == 2 || func() bool { x += 1000; return false }() {
		fmt.Println("or", x)
	}
	fmt.Println(x)

	// A bounds guard: the index is out of range when the left is false.
	s := []int{1, 2, 3}
	i := 5
	if i < len(s) && s[i] > 0 {
		fmt.Println("never")
	}
	if i >= len(s) || s[i] > 0 {
		fmt.Println("guarded")
	}
}
