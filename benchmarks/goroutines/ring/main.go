// ring: two goroutines pass a token over unbuffered channels 500,000
// times. Measures a blocking hand-off.
package main

import "fmt"

const rounds = 500000

func relay(in chan int, out chan int) {
	for i := 0; i < rounds; i++ {
		v := <-in
		out <- v + 1
	}
}

func drive(a chan int, b chan int, done chan int) {
	v := 0
	for i := 0; i < rounds; i++ {
		a <- v
		w := <-b
		v = w
	}
	done <- v
}

func main() {
	a := make(chan int)
	b := make(chan int)
	done := make(chan int, 1)
	go relay(a, b)
	go drive(a, b, done)
	v := <-done
	fmt.Println(v)
}
