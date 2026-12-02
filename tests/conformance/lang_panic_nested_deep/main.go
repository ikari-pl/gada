// lang_panic_nested_deep: more than 16 panics in flight at once on one
// goroutine. Each level defers rec (which recovers) and next (which
// opens the next level and panics again), so with depth 20 all twenty
// panics are pending when the innermost deferred recover runs. Go has
// no nesting limit; every rec must see its own level's value, never
// nil (GADA once capped the stack at 16 and turned the overflow into a
// runtime error that the next recover() silently stopped).
package main

import "fmt"

var depth = 0

func rec() {
	r := recover()
	fmt.Println("rec at", depth, r)
}

func next() {
	depth--
	level()
}

func level() {
	if depth == 0 {
		return
	}
	defer rec()
	defer next()
	panic(depth)
}

func main() {
	depth = 20
	level()
	fmt.Println("end")
}
