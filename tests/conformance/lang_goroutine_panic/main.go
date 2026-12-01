// An unrecovered panic in a goroutine ends the whole program: Go prints
// "panic: 3" and exits 2 before main's sleep is over. GADA used to
// swallow it, so main finished and the program exited 0. The WaitGroup
// shape, where main waits for the goroutine, is lang_goroutine_panic_wg.
package main

import (
	"fmt"
	"time"
)

func worker() {
	panic(3)
}

func main() {
	go worker()
	time.Sleep(200 * time.Millisecond)
	fmt.Println("main finished")
}
