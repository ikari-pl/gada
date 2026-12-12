// An unrecovered panic in a goroutine that main waits for with a
// sync.WaitGroup: the goroutine's deferred call runs, then Go prints
// "panic: 3" and exits 2 without returning from wg.Wait. GADA used to
// swallow the panic, so Done was never reached and main hung.
package main

import (
	"fmt"
	"sync"
)

var wg sync.WaitGroup

func say(s string) { fmt.Println(s) }

func worker() {
	defer say("worker defer")
	panic(3)
}

func main() {
	wg.Add(1)
	go worker()
	wg.Wait()
	fmt.Println("not reached")
}
