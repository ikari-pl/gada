// pipeline: 300,000 values pass through four stages joined by
// channels with room for 16 values. Each stage does a little work.
package main

import "fmt"

const items = 300000

func source(out chan int) {
	for i := 0; i < items; i++ {
		out <- i
	}
	close(out)
}

func stage(in chan int, out chan int, k int) {
	for v := range in {
		s := v
		for i := 0; i < 20; i++ {
			s = s + (v+i)%k
		}
		out <- s % 1000
	}
	close(out)
}

func main() {
	a := make(chan int, 16)
	b := make(chan int, 16)
	c := make(chan int, 16)
	d := make(chan int, 16)
	go source(a)
	go stage(a, b, 3)
	go stage(b, c, 5)
	go stage(c, d, 7)
	total := 0
	for v := range d {
		total = total + v
	}
	fmt.Println(total)
}
