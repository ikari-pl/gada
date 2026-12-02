// A goroutine spawned by a function that returns before the goroutine
// runs: from a helper (with and without arguments, from a loop) and
// from an immediately called literal, in a helper and in main. The
// goroutine's entry point must not live in the spawning frame, which
// is gone by the time the scheduler starts it (this crashed on x86-64
// Linux with "fatal error: runtime: out of memory").
package main

import "fmt"

var done = make(chan int)

func worker(ch chan int, v int) { ch <- v * 2 }

func ping() { done <- 1 }

func start(ch chan int, v int) {
	go worker(ch, v)
}

func startNoArg() {
	go ping()
}

func startMany(ch chan int, n int) {
	for i := 1; i <= n; i++ {
		go worker(ch, i)
	}
}

func startInLiteral(ch chan int) {
	func() { go worker(ch, 50) }()
}

func main() {
	ch := make(chan int)
	start(ch, 21)
	a := <-ch
	fmt.Println(a)

	startNoArg()
	d := <-done
	fmt.Println(d)

	startMany(ch, 4)
	sum := 0
	for i := 0; i < 4; i++ {
		v := <-ch
		sum += v
	}
	fmt.Println(sum)

	startInLiteral(ch)
	b := <-ch
	fmt.Println(b)

	func() { go worker(ch, 7) }()
	c := <-ch
	fmt.Println(c)
}
