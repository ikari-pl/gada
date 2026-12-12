// lang_select_forever: `select {}` blocks main forever while another
// goroutine keeps running: it ticks three times, then panics, which
// ends the program ("panic: done ticking", exit 2). GADA once raised at
// once ("select with no cases"), so the goroutine never ran and a
// server kept alive by select{} would stop immediately.
package main

import (
	"fmt"
	"time"
)

func w() {
	for i := 0; i < 3; i++ {
		time.Sleep(50 * time.Millisecond)
		fmt.Println("tick", i)
	}
	panic("done ticking")
}

func main() {
	go w()
	select {}
}
