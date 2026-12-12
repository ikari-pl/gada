// timers: 2,000 goroutines each sleep one millisecond 20 times.
// Measures the timer queue and waking many sleepers at once.
package main

import (
	"fmt"
	"sync"
	"time"
)

const goroutines = 2000
const naps = 20

var wg sync.WaitGroup

func nap(out chan int) {
	for i := 0; i < naps; i++ {
		time.Sleep(time.Millisecond)
	}
	out <- naps
	wg.Done()
}

func main() {
	out := make(chan int, goroutines)
	wg.Add(goroutines)
	for g := 0; g < goroutines; g++ {
		go nap(out)
	}
	wg.Wait()
	total := 0
	for g := 0; g < goroutines; g++ {
		v := <-out
		total = total + v
	}
	fmt.Println(total)
}
