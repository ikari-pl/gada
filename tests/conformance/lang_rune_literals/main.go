// Rune literals are int32 values: they print as numbers, compare and
// do arithmetic, convert to and from other kinds, and string(r)
// encodes UTF-8 (U+FFFD for a non-rune). A rune literal in a byte
// context ('\n' as a byte argument, b == 'a') is that byte.
package main

import "fmt"

func shift(r rune) rune { return r + 1 }

func main() {
	a := 'x'
	nl := '\n'
	e := 'é'
	u := 'é'
	q := '\''
	euro := '€'
	fmt.Println(a, nl, e, u, q, euro, '\t', '\x41', '\101')
	if e == u && a < 'y' {
		fmt.Println("rune compare ok")
	}
	fmt.Println(shift(a), a-'a', 'z'-a)
	var r rune = 0x1F600
	fmt.Println(r, string(r), string(e), string(euro), string(a))
	n := 65
	fmt.Println(string(rune(n)), string(rune(-1)), string(rune(0xD800)))
	bs := []byte("abc")
	if bs[0] == 'a' {
		fmt.Println("byte compare ok")
	}
	bs[1] = 'Z'
	bs[2] -= 'a' - 'A'
	fmt.Println(string(bs))
	var big int64 = 0x110000
	if string(rune(big)) == "�" {
		fmt.Println("non-rune is U+FFFD")
	}
	total := 0
	for _, c := range "hé€" {
		total += int(c)
	}
	fmt.Println(total)
}
