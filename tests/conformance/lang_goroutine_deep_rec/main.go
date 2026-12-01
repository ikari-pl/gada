package main

import "fmt"

// Finite but deep recursion (200000 frames) inside a goroutine. Go's
// goroutine stacks grow on demand, so this prints 200000 and exits 0.
// GADA runs each goroutine on a fixed 256 KiB libco stack, which this
// overflows (stack overflow -> fatal error). Main-task recursion of the
// same depth runs on the process stack and is not affected.
func f(n int) int {
	if n == 0 {
		return 0
	}
	return f(n-1) + 1
}

func w(ch chan int) { ch <- f(200000) }

func main() {
	ch := make(chan int)
	go w(ch)
	v := <-ch
	fmt.Println(v)
}
