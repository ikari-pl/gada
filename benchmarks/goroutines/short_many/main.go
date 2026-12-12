// short_many: 500,000 short-lived goroutines, at most 1,000 alive at once,
// each doing a little arithmetic. Measures spawn, schedule and reap.
package main

import (
	"fmt"
	"sync"
)

const batches = 500
const perBatch = 1000

var wg sync.WaitGroup

func task(n int, out chan int) {
	s := 0
	for i := 0; i < 100; i++ {
		s = s + n*i%7
	}
	out <- s
	wg.Done()
}

func main() {
	out := make(chan int, perBatch)
	total := 0
	for b := 0; b < batches; b++ {
		wg.Add(perBatch)
		for i := 0; i < perBatch; i++ {
			go task(i, out)
		}
		wg.Wait()
		for i := 0; i < perBatch; i++ {
			v := <-out
			total = total + v
		}
	}
	fmt.Println(total)
}
