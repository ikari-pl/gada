// lang_closure_self_name: a bound literal's body may select a struct
// field, or declare and use a local of its own, spelled like the
// binding. Regression: both were rejected as references to an outer
// name the nested subprogram would hide.
package main

import "fmt"

type P struct{ step int }

func main() {
	q := P{step: 3}
	step := func() int { return q.step + 1 }
	fmt.Println(step())

	f := func() int {
		f := 10
		return f * 2
	}
	fmt.Println(f())
}
