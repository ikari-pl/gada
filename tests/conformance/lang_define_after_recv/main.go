package main

import "fmt"

// A define whose value arrives through a statement (a channel receive, a
// comma-ok form, a multi-value call) and the defines after it run in
// source order.

type shape interface{ area() int }

type square struct{ side int }

func (s square) area() int { return s.side * s.side }

func asShape(n int) shape { return square{n} }

var trace int

func step(d int) int {
	trace = trace*10 + d
	return trace
}

func pair(d int) (int, int) { return step(d), d }

func worker(rel chan int) int {
	x := <-rel
	bad := x
	bad++
	return bad
}

func commaOK(c chan int) int {
	x, ok := <-c
	y := x
	z := 100
	if ok {
		z = z + y
	}
	return z
}

func recvThenCall(c chan int) int {
	x := <-c
	a, b := pair(x)
	d := a + b
	return d
}

func calls() int {
	a, b := pair(1)
	c := step(2)
	d, e := step(3), step(4)
	f, g := pair(5)
	return a + b + c + d + e + f + g
}

func viaInterface(c chan int) int {
	x := <-c
	s := asShape(x)
	r := s.area()
	return r
}

func assertThenRecv(v shape, c chan int) int {
	n, ok := v.(square)
	x := <-c
	m := n.side + x
	if ok {
		return m
	}
	return -m
}

func inBlock(c chan int) int {
	t := 0
	for i := 0; i < 3; i++ {
		t = t + 1
		x := <-c
		s := asShape(x)
		y := s.area() + t
		t = t + y
	}
	return t
}

func deferred(c chan int, out chan int) {
	x := <-c
	y := x + 1
	defer send(out, y)
	y = 0
}

func send(c chan int, n int) { c <- n }

var outer = 5

func label() string { return "label" }

func shadowRecv(c chan int) int {
	x := <-c
	y := outer
	outer := 100
	return x + 10*y + outer
}

func shadowMulti() int {
	a, b := pair(1)
	y := outer + a
	outer := 100
	return y + b + outer
}

func shadowArg() int {
	a, b := pair(outer)
	outer := 100
	return a + b + outer
}

func shadowInBlock(c chan int) int {
	t := 0
	for i := 0; i < 2; i++ {
		t = t + outer
		x := <-c
		y := outer
		outer := 100
		t = t + x + 10*y + outer
	}
	return t
}

func lateString(c chan int) int {
	x := <-c
	s := label()
	fmt.Println(s)
	return x
}

func main() {
	rel := make(chan int, 8)
	rel <- 41
	m := <-rel
	k := m + 1
	fmt.Println("main", m, k)
	rel <- 41
	fmt.Println("worker", worker(rel))
	rel <- 7
	fmt.Println("commaOK", commaOK(rel))
	rel <- 4
	fmt.Println("recvThenCall", recvThenCall(rel))
	trace = 0
	fmt.Println("calls", calls(), trace)
	rel <- 9
	fmt.Println("viaInterface", viaInterface(rel))
	rel <- 5
	fmt.Println("assertThenRecv", assertThenRecv(asShape(37), rel))
	rel <- 1
	rel <- 2
	rel <- 3
	fmt.Println("inBlock", inBlock(rel))
	out := make(chan int, 1)
	rel <- 8
	deferred(rel, out)
	last := <-out
	fmt.Println("deferred", last)
	rel <- 1
	fmt.Println("shadowRecv", shadowRecv(rel))
	trace = 0
	fmt.Println("shadowMulti", shadowMulti())
	trace = 0
	fmt.Println("shadowArg", shadowArg())
	rel <- 1
	rel <- 2
	fmt.Println("shadowInBlock", shadowInBlock(rel))
	rel <- 3
	fmt.Println("lateString", lateString(rel))
}
