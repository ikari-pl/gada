// parked_hold: 10,000 goroutines block on a channel and stay blocked
// for ten seconds, so that tools/bench_pagemap.py can read the
// process's memory map while they are parked. Then they are released.
package main

import (
	"fmt"
	"time"
)

const goroutines = 10000

func wait(gate chan int, out chan int) {
	v := <-gate
	out <- v
}

func main() {
	gate := make(chan int)
	out := make(chan int, goroutines)
	for i := 0; i < goroutines; i++ {
		go wait(gate, out)
	}
	time.Sleep(10 * time.Second)
	for i := 0; i < goroutines; i++ {
		gate <- 1
	}
	total := 0
	for i := 0; i < goroutines; i++ {
		v := <-out
		total = total + v
	}
	fmt.Println(total)
}
