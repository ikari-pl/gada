// create: 1,000,000 goroutines, each of which starts the next and
// exits. Measures spawn and exit with one goroutine alive at a time.
// After Go's BenchmarkCreateGoroutines.
package main

import "fmt"

const count = 1000000

func next(n int, done chan int) {
	if n == 0 {
		done <- count
		return
	}
	go next(n-1, done)
}

func main() {
	done := make(chan int)
	go next(count, done)
	v := <-done
	fmt.Println(v)
}
