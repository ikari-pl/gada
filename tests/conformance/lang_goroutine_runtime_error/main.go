// lang_goroutine_runtime_error: a runtime error in a goroutine with no
// deferred calls, in a program that also has a panic() somewhere (so
// it carries a panic instance). Go reports the runtime error and exits
// 2; main's "end" never prints. GADA once took the uncaptured runtime
// error for a recovered panic and let main finish with exit 0.
package main

import (
	"fmt"
	"time"
)

func worker(n int) {
	d := 0
	q := n / d
	fmt.Println("worker", q)
}

func never(x int) {
	if x > 100 {
		panic("never")
	}
}

func main() {
	never(1)
	fmt.Println("start")
	go worker(3)
	time.Sleep(time.Second)
	fmt.Println("end")
}
