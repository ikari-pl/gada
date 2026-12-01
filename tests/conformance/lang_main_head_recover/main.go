// lang_main_head_recover: main's leading := initialisers can raise (an
// index, a division), but do not; a runtime error later in main's body
// is recovered by main's deferred call, and the program exits 0. The
// head defines run inside main's crash handler, which must capture a
// runtime error only once: an error from the body was already turned
// into a panic before the deferred call recovered it.
package main

import "fmt"

func rec() { fmt.Println("rec", recover()) }

func main() {
	s := []int{1, 2, 3}
	first := s[0]
	d := 6 / s[1]
	defer rec()
	fmt.Println(first, d)
	fmt.Println(s[first+d])
}
