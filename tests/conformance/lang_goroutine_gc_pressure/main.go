// Slices and maps reachable only from goroutines survive collections
// that the goroutines do not ask for.
//
// The companion of lang_goroutine_gc_roots without runtime.GC() inside
// the goroutines: main forces collections while the goroutines run, and
// the goroutines churn garbage so the collector also runs on its own at
// their allocation points. Before goroutine stacks were collector roots
// this crashed ("fatal error: stack overflow" from the corrupted heap)
// on every run.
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
	bad := check(id+100, seed, 300)
	m := map[int]int{}
	for i := 0; i < 500; i++ {
		m[i] = id*1000 + i
		if i%50 == 0 {
			runtime.Gosched()
			_ = build(id+500, 200)
		}
	}
	s := build(id, 500)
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
	for k := 0; k < 50; k++ {
		runtime.GC()
	}
	total := 0
	for id := 0; id < n; id++ {
		r := <-results
		total += r
	}
	fmt.Println("goroutines:", n, "bad:", total)
}
