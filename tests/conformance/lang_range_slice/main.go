package main

import "fmt"

func sum(xs []int) int {
	t := 0
	for _, x := range xs {
		t += x
	}
	return t
}

func main() {
	s := []int{10, 20, 30, 40}

	// for k, v := range / for k := range / for range
	for i, v := range s {
		fmt.Println(i, v)
	}
	for i := range s {
		fmt.Println("index", i)
	}
	n := 0
	for range s {
		n++
	}
	fmt.Println("count", n)
	for _, v := range s {
		fmt.Println("value", v)
	}
	fmt.Println("sum", sum(s))

	// The range expression is evaluated once: appending to the
	// variable inside the loop does not extend the iteration.
	for i, v := range s {
		if i == 0 {
			s = append(s, 99)
		}
		fmt.Println("snapshot", v)
	}
	fmt.Println("len after", len(s))

	// Element writes through the variable are seen by later iterations
	// (the snapshot shares the backing array).
	t := []int{1, 2, 3}
	for i, v := range t {
		if i+1 < len(t) {
			t[i+1] = t[i+1] * 10
		}
		fmt.Println("shared", v)
	}

	// Assigning the iteration variables does not disturb the loop.
	for i, v := range t {
		i = i + 100
		v = v * 2
		fmt.Println("mutated", i, v)
	}

	// The `=` form assigns existing variables, which keep the last
	// values after the loop.
	k, w := -1, -1
	for k, w = range t {
	}
	fmt.Println("after =", k, w)
	k = -1
	for k = range t {
	}
	fmt.Println("after = key", k)

	// break and continue.
	for i, v := range s {
		if i == 1 {
			continue
		}
		if v == 40 {
			break
		}
		fmt.Println("bc", i, v)
	}

	// Nested ranges: break/continue bind to the innermost loop.
	for _, a := range []int{1, 2, 3} {
		for _, b := range []int{1, 2, 3} {
			if b == 2 {
				continue
			}
			if a == 2 {
				break
			}
			fmt.Println("nested", a, b)
		}
	}

	// An empty and a nil slice run zero iterations.
	var empty []int
	for range empty {
		fmt.Println("never")
	}
	for i := range []int{} {
		fmt.Println("never", i)
	}

	// Per-iteration variables (Go 1.22): each iteration's v is fresh.
	// Observing the difference needs a closure or a pointer capturing v
	// (closures item); here a variable declared in the body is also
	// fresh each iteration.
	for _, v := range []int{5, 6} {
		acc := 0
		acc += v
		fmt.Println("fresh", acc)
	}
}
