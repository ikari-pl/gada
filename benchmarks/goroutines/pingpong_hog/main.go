// pingpong_hog: two goroutines pass a token 200,000 times while four
// others compute without ever blocking. Shows whether goroutines that
// keep a worker busy hold back the two that hand off. After Go's
// BenchmarkPingPongHog.
package main

import "fmt"

const rounds = 200000
const hogs = 4
const hogSteps = 60000000

func hog(n int, out chan int) {
	s := 0
	for i := 0; i < hogSteps; i++ {
		s = s + (i^n)%7
	}
	out <- s % 1000
}

func ping(a chan int, b chan int, out chan int) {
	v := 0
	for i := 0; i < rounds; i++ {
		a <- v
		w := <-b
		v = w
	}
	out <- v
}

func pong(a chan int, b chan int) {
	for i := 0; i < rounds; i++ {
		v := <-a
		b <- v + 1
	}
}

func main() {
	a := make(chan int)
	b := make(chan int)
	out := make(chan int, hogs+1)
	for h := 0; h < hogs; h++ {
		go hog(h, out)
	}
	go pong(a, b)
	go ping(a, b, out)
	total := 0
	for h := 0; h < hogs+1; h++ {
		v := <-out
		total = total + v
	}
	fmt.Println(total)
}
