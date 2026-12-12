// parked: 10,000 goroutines alive at once, all blocked, then released.
// Mostly a memory benchmark (peak resident size).
package main

import "fmt"

const goroutines = 10000

func wait(gate chan int, out chan int) {
	v := <-gate
	out <- v
}

func main() {
	gate := make(chan int)
	out := make(chan int, goroutines)
	for i := 0; i < goroutines; i++ {
		go wait(gate, out)
	}
	for i := 0; i < goroutines; i++ {
		gate <- i
	}
	total := 0
	for i := 0; i < goroutines; i++ {
		v := <-out
		total = total + v
	}
	fmt.Println(total)
}
