// Streams thousands of values through one-slot channels, so the sender
// keeps finding the buffer full and parking while the receiver, on
// another OS thread, drains it. The runtime used to lose the wakeup
// when the drain landed between the sender's "buffer full" check and
// its park: the sender parked beside an empty buffer, and nothing ever
// woke it (lang_range_chan hung intermittently under load). Each shape
// below crosses that window thousands of times per run.
//
// The select rounds add a receiver that polls (select yields instead of
// parking). When producer and consumer shared a worker, the consumer's
// yield loop kept the worker's local queue non-empty, so the producer
// it had just unparked never left the worker's inbox: a livelock.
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

// A polling receiver: select's receive never parks.
func consumeSelect(c chan int, done chan int) {
	sum := 0
	for {
		select {
		case v, ok := <-c:
			if ok {
				sum += v
			} else {
				done <- sum
				return
			}
		}
	}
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

	for round := range 3 {
		c := make(chan int)
		done := make(chan int)
		go produce(c, 5000)
		go consumeSelect(c, done)
		fmt.Println("select round", round, "sum", wait(done))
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
