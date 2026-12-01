// Streams thousands of values through one-slot channels, so the sender
// keeps finding the buffer full and parking while the receiver, on
// another OS thread, drains it. The runtime used to lose the wakeup
// when the drain landed between the sender's "buffer full" check and
// its park: the sender parked beside an empty buffer, and nothing ever
// woke it (lang_range_chan hung intermittently under load). Each shape
// below crosses that window thousands of times per run.
package main

import "fmt"

func produce(c chan int, n int) {
	for i := range n {
		c <- i + 1
	}
	close(c)
}

// A parking receiver: range blocks on the empty buffer.
func consumeRange(c chan int, done chan int) {
	sum := 0
	for v := range c {
		sum += v
	}
	done <- sum
}

// The receive sits at the head of a body (a bare <-done inside an
// expression is a separate, unsupported shape).
func wait(done chan int) int {
	s := <-done
	return s
}

func main() {
	for round := range 3 {
		c := make(chan int)
		done := make(chan int)
		go produce(c, 5000)
		go consumeRange(c, done)
		fmt.Println("range round", round, "sum", wait(done))
	}

	// The main task receives too (it polls rather than parks).
	m := make(chan int, 1)
	go produce(m, 300)
	sum := 0
	for v := range m {
		sum += v
	}
	fmt.Println("main sum", sum)
}
