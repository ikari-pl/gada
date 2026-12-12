// lang_goroutine_panic_wake: a goroutine panics and its deferred call
// is what wakes main (`defer done()` calling wg.Done). Go lets the
// panicking goroutine finish its deferred calls and report the panic
// before main may return: "panic: in worker", exit 2. GADA once let
// the woken main return first and exit 0. main prints nothing after
// the wait, since whether it gets to print before the report is a
// scheduling race in Go too.
package main

import (
	"fmt"
	"sync"
)

var wg sync.WaitGroup

func done() { wg.Done() }

func worker() {
	defer done()
	panic("in worker")
}

func main() {
	fmt.Println("start")
	wg.Add(1)
	go worker()
	wg.Wait()
}
