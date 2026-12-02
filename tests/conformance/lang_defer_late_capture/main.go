package main

import "fmt"

// Deferred literals that capture variables which can only be declared
// after a statement ran: an interface variable after a multi-value call or
// a receive, and a variable shadowing one an earlier initialiser read.

type shape interface{ area() int }

type square struct{ side int }

func (s square) area() int { return s.side * s.side }

func mk(n int) shape { return square{n} }

func two() (int, int) {
	fmt.Println("two")
	return 1, 2
}

func boom() (int, int) {
	panic("boom")
}

func plain() {
	a, b := two()
	q := mk(3)
	defer func() { fmt.Println("plain", q.area()) }()
	fmt.Println(a, b)
}

func result() (r int) {
	a, b := two()
	q := mk(a + b)
	defer func() { r = r + q.area() }()
	return 100
}

func unnamed() int {
	a, b := two()
	q := mk(a + b)
	defer func() { fmt.Println("unnamed", q.area()) }()
	return a + q.area()
}

func recovers(c chan int) (r int) {
	x := <-c
	q := mk(x)
	defer func() {
		if v := recover(); v != nil {
			r = q.area()
		}
	}()
	panic("inner")
}

var n = 5

func shadow(c chan int) {
	x := <-c
	y := n
	n := 100
	defer func() { fmt.Println("shadow", x, y, n) }()
	n++
}

func prefixPanics() {
	a, b := boom()
	q := mk(a + b)
	defer func() { fmt.Println("never", q.area()) }()
}

func outer() {
	defer func() {
		if v := recover(); v != nil {
			fmt.Println("outer recovered")
		}
	}()
	prefixPanics()
}

func main() {
	p, q := two()
	s := mk(p + q)
	c := make(chan int, 4)
	defer func() { fmt.Println("main", s.area()) }()
	plain()
	fmt.Println(result())
	fmt.Println(unnamed())
	c <- 4
	fmt.Println(recovers(c))
	c <- 1
	shadow(c)
	outer()
}
