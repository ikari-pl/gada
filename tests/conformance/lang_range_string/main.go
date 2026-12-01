package main

import "fmt"

func main() {
	// Byte offsets advance by each rune's UTF-8 width: é is 2 bytes,
	// € is 3, 😀 is 4.
	for i, r := range "héllo €😀!" {
		fmt.Println(i, r)
	}

	s := "aé€"
	for i := range s {
		fmt.Println("key", i)
	}
	n := 0
	for range s {
		n++
	}
	fmt.Println("runes", n)
	for _, r := range s {
		fmt.Println("rune", r)
	}

	// Invalid UTF-8: every bad byte decodes to U+FFFD (65533) with
	// width 1 — a stray continuation byte, a truncated sequence, an
	// out-of-range lead byte, an overlong encoding and a surrogate.
	for i, r := range "a\x80b\xe2\x82c\xffd\xc0\xafe\xed\xa0\x80f" {
		fmt.Println("bad", i, r)
	}

	// A truncated sequence at the very end.
	for i, r := range "z\xf0\x9f\x98" {
		fmt.Println("tail", i, r)
	}

	// An empty string runs no iterations.
	for i := range "" {
		fmt.Println("never", i)
	}

	// The `=` form, break and continue.
	pos := -1
	for pos = range "xyz" {
	}
	fmt.Println("after", pos)
	for i, r := range "abcdef" {
		if r == 98 { // 'b' (rune literals: numeric-types item)
			continue
		}
		if i == 4 {
			break
		}
		fmt.Println("bc", i, r)
	}

	// Assigning the variables inside the body does not move the
	// iteration.
	for i, r := range "pq" {
		i += 100
		r += 1
		fmt.Println("mutated", i, r)
	}
}
