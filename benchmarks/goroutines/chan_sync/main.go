// chan_sync: 8 pairs of goroutines, each pair moving 100,000 values
// over its own unbuffered channel. Measures a blocking send and
// receive with every worker busy. After Go's BenchmarkChanSync.
package main

import "fmt"

const pairs = 8
const rounds = 100000

func send(c chan int) {
	for i := 0; i < rounds; i++ {
		c <- i
	}
}

func recv(c chan int, out chan int) {
	s := 0
	for i := 0; i < rounds; i++ {
		v := <-c
		s = s + v%3
	}
	out <- s
}

func main() {
	out := make(chan int, pairs)
	for p := 0; p < pairs; p++ {
		c := make(chan int)
		go send(c)
		go recv(c, out)
	}
	total := 0
	for p := 0; p < pairs; p++ {
		v := <-out
		total = total + v
	}
	fmt.Println(total)
}
