// lang_closure_multi_result: immediately-called function literals with
// more than one result, in a := and an =, at the head of a body, after
// other statements, in nested blocks, under defers and in a loop.
package main

import "fmt"

func done() { fmt.Println("done") }

func g() (r int) {
	defer done()
	a, b := func() (int, int) { return 1, 2 }()
	return a + b
}

func k() int {
	defer func() { recover() }()
	a, b := func() (int, int) { return 3, 4 }()
	return a * b
}

func named() (int, int) {
	a, b := func() (x, y int) {
		x = 5
		y = 6
		return
	}()
	return b, a
}

func main() {
	a, b := func() (int, int) { return 1, 2 }()
	fmt.Println(a, b)
	a, b = func() (int, int) { return b, a }()
	fmt.Println(a, b)
	fmt.Println(g(), k())
	fmt.Println(named())
	n := 5
	c, d := func() (int, int) {
		e, f := func() (int, int) { return n, n + 1 }()
		return f, e
	}()
	fmt.Println(c, d)
	if n > 0 {
		s, t := func() (string, int) { return "s", n }()
		fmt.Println(s, t)
	}
	for i := 0; i < 2; i++ {
		p, q := func(m int) (int, int) { return i, i * m }(3)
		fmt.Println(p, q)
	}
}
