package main

import "fmt"

func three() int {
	fmt.Println("evaluated")
	return 3
}

func main() {
	for i := range 3 {
		fmt.Println(i)
	}
	n := 4
	for i := range n {
		fmt.Println("n", i)
	}
	for range 2 {
		fmt.Println("tick")
	}

	// The count is evaluated once.
	for i := range three() {
		fmt.Println("once", i)
	}

	// Zero and negative counts run no iterations.
	for i := range 0 {
		fmt.Println("never", i)
	}
	m := -5
	for i := range m {
		fmt.Println("never", i)
	}

	// Changing the bound or the variable inside the body does not
	// change the iteration.
	for i := range n {
		n = 1
		i += 10
		fmt.Println("body", i)
	}
	fmt.Println("n now", n)

	// The `=` form leaves the variable at its last value.
	j := 42
	for j = range 5 {
	}
	fmt.Println("j", j)

	// break / continue.
	total := 0
	for i := range 10 {
		if i%2 == 0 {
			continue
		}
		if i > 7 {
			break
		}
		total += i
	}
	fmt.Println("total", total)

	// break and continue also work in counting and bare for loops.
	for i := 0; i < 6; i++ {
		if i == 1 {
			continue
		}
		if i == 4 {
			break
		}
		fmt.Println("for", i)
	}
	c := 0
	for {
		c++
		if c < 3 {
			continue
		}
		break
	}
	fmt.Println("bare", c)

	// Nested: each break/continue binds to its own loop.
	for i := range 3 {
		for j := range 3 {
			if j > i {
				break
			}
			fmt.Println("pair", i, j)
		}
	}
}
