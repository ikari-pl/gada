// lang_main_head_panic: a panic in one of main's leading := initialisers,
// before main defers anything. Go reports "panic: boom in init expr" and
// exits 2. GADA once declared these defines in procedure Main's
// declarative part, outside main's crash handler, so the panic escaped
// to GNAT's last-chance handler (exit 1, no "panic:" line).
package main

import "fmt"

func rec() { fmt.Println("rec", recover()) }

func boom(n int) int {
	if n > 0 {
		panic("boom in init expr")
	}
	return n
}

func main() {
	a := boom(0)
	x := boom(a + 1)
	defer rec()
	fmt.Println(x)
}
