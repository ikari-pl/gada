// An unrecovered panic in a goroutine ends the whole program: Go prints
// "panic: 3" and exits 2 before main's sleep is over. GADA swallows it,
// main finishes and the program exits 0. (A main that waits for the
// goroutine with a WaitGroup hangs instead; this sleep-based shape is
// used so the harness cannot hang on it.)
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
