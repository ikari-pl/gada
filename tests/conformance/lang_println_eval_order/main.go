// lang_println_eval_order: Go evaluates every fmt.Println operand
// before it prints any, so an operand that panics leaves nothing on the
// line: a recovered division by zero prints only "rec: ...", and the
// last, unrecovered one prints nothing before "panic: runtime error:
// integer divide by zero" (exit 2). GADA once printed the operands
// before the failing one ("value ").
package main

import "fmt"

func show() { fmt.Println("rec:", recover()) }

func div(a, b int) {
	defer show()
	fmt.Println("value", a/b, "after")
}

func idx(s []int, i int) {
	defer show()
	fmt.Println("elem", s[i])
}

func main() {
	div(10, 2)
	div(1, 0)
	idx([]int{1, 2}, 1)
	idx([]int{1, 2}, 5)
	d := 0
	fmt.Println("value", 10/d)
}
