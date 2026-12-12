// lang_goroutine_runtime_error_wake: as lang_goroutine_panic_wake, but
// the goroutine fails with a runtime error (an index out of range) in a
// program that never calls panic or recover. Go reports "panic:
// runtime error: index out of range [3] with length 1" and exits 2;
// GADA once let the woken main return and exit 0.
package main

import (
	"fmt"
	"sync"
)

var wg sync.WaitGroup

func done() { wg.Done() }

func worker(n int) {
	defer done()
	s := []int{1}
	fmt.Println(s[n])
}

func main() {
	fmt.Println("start")
	wg.Add(1)
	go worker(3)
	wg.Wait()
}
