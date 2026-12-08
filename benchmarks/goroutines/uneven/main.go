// uneven: 240 goroutines all start and block first, then 24 of them turn
// out to be heavy. A scheduler that pins a started goroutine to one thread
// leaves threads idle while heavy goroutines queue behind each other.
package main

import "fmt"

const goroutines = 240
const heavyEvery = 10
const steps = 40000000

func work(id int, start chan int, out chan int) {
	<-start
	n := 1000
	if id%heavyEvery == 0 {
		n = steps
	}
	x := id + 1
	for i := 0; i < n; i++ {
		x = (x*1103515245 + 12345) % 2147483648
	}
	out <- x
}

func main() {
	start := make(chan int)
	out := make(chan int, goroutines)
	for i := 0; i < goroutines; i++ {
		go work(i, start, out)
	}
	for i := 0; i < goroutines; i++ {
		start <- 1
	}
	total := 0
	for i := 0; i < goroutines; i++ {
		v := <-out
		total = total + v
	}
	fmt.Println(total)
}
