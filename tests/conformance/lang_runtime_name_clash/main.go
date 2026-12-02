// lang_runtime_name_clash: Go functions and bound literals named like
// the runtime helpers fmt.Println lowers to (Print, New_Line) must not
// capture its output. Regression: the helpers were called unqualified,
// so a user subprogram Print / New_Line hid or replaced them.
package main

import "fmt"

var count = 0

func print(s string) { count++ }

func literals() {
	total := 0
	new_line := func() { total++ }
	new_line()
	fmt.Println("a")
	fmt.Println(total)
}

func main() {
	print("x")
	fmt.Println("hello")
	fmt.Println(count)
	literals()
}
