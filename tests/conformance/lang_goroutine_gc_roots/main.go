// Slices and maps reachable only from goroutines survive collections.
//
// Every goroutine builds a slice and a map whose backing stores live in
// the collected heap and are referenced only from its own stack, and it
// yields (so its stack is parked on a worker) and forces collections
// (from a goroutine stack, on a worker thread) while it builds them. Each
// also receives a slice built by main through the go statement's
// argument record, while main forces a collection with most of those
// goroutines not yet started. Before the scheduler's worker threads,
// goroutine stacks and spawn records were collector roots, the
// collector reclaimed such backing stores while they were still in use
// (or aborted: "Collecting from unknown thread").
package main

import (
	"fmt"
	"runtime"
)

func build(id int, n int) []int {
	s := []int{}
	for i := 0; i < n; i++ {
		s = append(s, id*1000+i)
		if i%64 == 0 {
			runtime.Gosched()
		}
	}
	return s
}

func check(id int, s []int, n int) int {
	bad := 0
	if len(s) != n {
		bad++
	}
	for i, v := range s {
		if v != id*1000+i {
			bad++
		}
	}
	return bad
}

func worker(id int, seed []int, results chan int) {
	runtime.GC()
	bad := check(id+100, seed, 300)
	m := map[int]int{}
	for i := 0; i < 500; i++ {
		m[i] = id*1000 + i
		if i%50 == 0 {
			runtime.Gosched()
			runtime.GC()
		}
	}
	s := build(id, 500)
	runtime.GC()
	bad += check(id, s, 500)
	for i := 0; i < 500; i++ {
		if m[i] != id*1000+i {
			bad++
		}
	}
	bad += check(id+100, seed, 300)
	results <- bad
}

func main() {
	const n = 16
	results := make(chan int)
	for id := 0; id < n; id++ {
		go worker(id, build(id+100, 300), results)
	}
	runtime.GC()
	total := 0
	for id := 0; id < n; id++ {
		r := <-results
		total += r
	}
	fmt.Println("goroutines:", n, "bad:", total)
}
