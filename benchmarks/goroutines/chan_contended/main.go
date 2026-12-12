// chan_contended: 8 goroutines send 100 values to one buffered channel
// and take 100 back, 2,000 times each. No goroutine ever blocks; the
// cost is the channel's lock. After Go's BenchmarkChanContended.
package main

import "fmt"

const goroutines = 8
const burst = 100
const rounds = 2000

func hammer(c chan int, out chan int) {
	s := 0
	for r := 0; r < rounds; r++ {
		for i := 0; i < burst; i++ {
			c <- 1
		}
		for i := 0; i < burst; i++ {
			v := <-c
			s = s + v
		}
	}
	out <- s
}

func main() {
	c := make(chan int, goroutines*burst)
	out := make(chan int, goroutines)
	for g := 0; g < goroutines; g++ {
		go hammer(c, out)
	}
	total := 0
	for g := 0; g < goroutines; g++ {
		v := <-out
		total = total + v
	}
	fmt.Println(total)
}
