// cpu_baseline: the arithmetic of `uneven`'s heavy goroutines, on main, with
// no goroutines at all. Its ratio is the speed of the generated code; only
// what `uneven` shows beyond it is the scheduler.
package main

import "fmt"

const steps = 240000000

func main() {
	x := 1
	for i := 0; i < steps; i++ {
		x = (x*1103515245 + 12345) % 2147483648
	}
	fmt.Println(x)
}
