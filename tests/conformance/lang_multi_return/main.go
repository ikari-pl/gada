package main

import (
	"errors"
	"fmt"
)

var errNegative = errors.New("negative")

func divmod(a, b int) (int, int) {
	return a / b, a % b
}

func checked(n int) (int, error) {
	if n < 0 {
		return 0, errNegative
	}
	if n == 0 {
		return 0, errors.New("zero")
	}
	return n * 2, nil
}

func triple(n int) (int, string, bool) {
	return n + 1, "three", n > 0
}

func swap(a, b int) (int, int) {
	return b, a
}

// forward returns another function's results unchanged.
func forward(n int) (int, error) {
	return checked(n)
}

func add(a, b int) int {
	return a + b
}

func report(v int, err error) {
	if err != nil {
		fmt.Println("report: error")
		return
	}
	fmt.Println("report:", v)
}

func bump(a, b int) (int, int) {
	return a + 1, b + 1
}

func greet(name string, n int) (string, int) {
	return "hi " + name, n * 2
}

func main() {
	q, r := divmod(17, 5)
	fmt.Println(q, r)

	x, err := checked(21)
	if err == nil {
		fmt.Println("ok", x)
	}
	x, err = checked(-1)
	if err == errNegative {
		fmt.Println("negative", x)
	}
	x, err = checked(0)
	if err != nil && err != errNegative {
		fmt.Println("other error", x)
	}

	n, s, pos := triple(4)
	if pos {
		fmt.Println(n, s)
	}

	a, b := swap(1, 2)
	fmt.Println(a, b)
	a, b = swap(a, b)
	fmt.Println(a, b)

	if v, err := forward(5); err == nil {
		fmt.Println("forward", v)
	} else {
		fmt.Println("unreachable", v)
	}
	if _, err := forward(-3); err != nil {
		fmt.Println("forward error")
	}

	fmt.Println(add(divmod(9, 4)))
	sum := add(swap(30, 12)) * 2
	fmt.Println(sum)
	report(checked(8))
	report(checked(-8))
	fmt.Println(bump(bump(1, 2)))

	g, l := greet("gada", 2)
	fmt.Println(g, l)
	g, l = greet("go", 1)
	fmt.Println(g, l)

	checked(1)
	divmod(1, 1)

	total := 0
	for i := 0; i < 3; i++ {
		d, m := divmod(i*10, 3)
		total += d + m
	}
	fmt.Println(total)
}
