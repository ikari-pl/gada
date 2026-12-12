// select_fan: four producers each feed their own unbuffered channel
// with 50,000 values and one goroutine takes them all with a
// four-way select.
package main

import "fmt"

const perProducer = 50000

func produce(c chan int, k int) {
	for i := 0; i < perProducer; i++ {
		c <- k
	}
}

func main() {
	c0 := make(chan int)
	c1 := make(chan int)
	c2 := make(chan int)
	c3 := make(chan int)
	go produce(c0, 1)
	go produce(c1, 2)
	go produce(c2, 3)
	go produce(c3, 4)
	total := 0
	for i := 0; i < 4*perProducer; i++ {
		select {
		case v := <-c0:
			total = total + v
		case v := <-c1:
			total = total + v
		case v := <-c2:
			total = total + v
		case v := <-c3:
			total = total + v
		}
	}
	fmt.Println(total)
}
