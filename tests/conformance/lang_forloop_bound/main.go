package main

import "fmt"

var calls int

var limit = 4

func grow() { limit = 8 }

func pair() (int, int) { return 2, 3 }

func add(a, b int) int { return a + b }

func lim() int {
	calls++
	return 3
}

func main() {
	// The bound changes inside the body: Go re-reads n every iteration.
	n := 3
	s := 0
	for i := 0; i < n; i++ {
		if i == 1 {
			n = 6
		}
		s += i
	}
	fmt.Println(s)

	// A side-effecting bound runs once per check: 4 calls for 3 iterations.
	t := 0
	for i := 0; i < lim(); i++ {
		t += i
	}
	fmt.Println(t)
	fmt.Println(calls)

	// Same with <=.
	calls = 0
	for i := 0; i <= lim(); i++ {
		t += i
	}
	fmt.Println(t)
	fmt.Println(calls)

	// The loop variable is advanced inside the body.
	u := 0
	for i := 0; i < 10; i++ {
		u += i
		i += 2
	}
	fmt.Println(u)

	// A package-level bound changed by a call in the body.
	v := 0
	for i := 0; i < limit; i++ {
		if i == 0 {
			grow()
		}
		v++
	}
	fmt.Println(v)

	// Plain counting loop with a constant bound and an untouched local.
	k := 5
	w := 0
	for i := 0; i < k; i++ {
		w += i
	}
	for i := 0; i < 3; i++ {
		w += i
	}
	fmt.Println(w)

	// A multi-value call forwarded in the condition, and a continue
	// that must still run the post statement.
	x := 0
	for i := 0; i < add(pair()); i++ {
		if i%2 == 0 {
			continue
		}
		x += i
	}
	fmt.Println(x)

	// A counting-down loop.
	y := 0
	for i := 5; i > 0; i-- {
		y = y*10 + i
	}
	fmt.Println(y)
}
