// chan_prodcons: 8 producers and 8 consumers share one channel with
// room for 100 values; each producer sends 100,000 values with a
// little work between them. After Go's BenchmarkChanProdCons100.
package main

import (
	"fmt"
	"sync"
)

const producers = 8
const consumers = 8
const perProducer = 100000

var wg sync.WaitGroup

func work(n int) int {
	s := 0
	for i := 0; i < 100; i++ {
		s = s + n*i%7
	}
	return s
}

func produce(c chan int) {
	for i := 0; i < perProducer; i++ {
		w := work(i)
		c <- w
	}
	wg.Done()
}

func consume(c chan int, out chan int) {
	s := 0
	for v := range c {
		w := work(v)
		s = s + w%5
	}
	out <- s
}

func main() {
	c := make(chan int, 100)
	out := make(chan int, consumers)
	wg.Add(producers)
	for p := 0; p < producers; p++ {
		go produce(c)
	}
	for k := 0; k < consumers; k++ {
		go consume(c, out)
	}
	wg.Wait()
	close(c)
	total := 0
	for k := 0; k < consumers; k++ {
		v := <-out
		total = total + v
	}
	fmt.Println(total)
}
