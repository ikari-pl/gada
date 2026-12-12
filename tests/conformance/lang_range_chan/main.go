package main

import "fmt"

func produce(c chan int, n int) {
	for i := range n {
		c <- i * i
	}
	close(c)
}

func main() {
	// Buffered: fill, close, then drain with range.
	c := make(chan int, 5)
	c <- 1
	c <- 2
	c <- 3
	close(c)
	for v := range c {
		fmt.Println(v)
	}

	// From a goroutine: range stops when the producer closes.
	d := make(chan int)
	go produce(d, 5)
	sum := 0
	for v := range d {
		sum += v
		fmt.Println("got", v)
	}
	fmt.Println("sum", sum)

	// for range c only counts receives.
	e := make(chan int, 3)
	e <- 7
	e <- 8
	close(e)
	n := 0
	for range e {
		n++
	}
	fmt.Println("count", n)

	// break leaves the remaining values in the channel; continue skips.
	f := make(chan int, 6)
	for i := range 6 {
		f <- i
	}
	close(f)
	for v := range f {
		if v == 1 {
			continue
		}
		if v == 3 {
			break
		}
		fmt.Println("bc", v)
	}
	rest := 0
	for range f {
		rest++
	}
	fmt.Println("rest", rest)

	// The `=` form.
	g := make(chan int, 2)
	g <- 40
	g <- 41
	close(g)
	last := 0
	for last = range g {
	}
	fmt.Println("last", last)
}
