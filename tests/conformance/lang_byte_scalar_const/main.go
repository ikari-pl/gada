// lang_byte_scalar_const: an integer constant in a byte context (a
// `var b byte = 250` initialiser, an assignment, a comparison) is a
// byte, so arithmetic on the variable wraps at 8 bits as Go's does,
// and a byte used as a shift count shifts by its value. Huge unsigned
// shift counts shift everything out instead of panicking.
package main

import "fmt"

const k byte = 7

func main() {
	var b byte = 250
	b += 10
	var d byte = 255
	d++
	var e byte = k
	e *= 40
	fmt.Println(int(b), int(d), int(e))

	b = 3
	if b == 3 {
		fmt.Println("three")
	}

	bs := []byte("ab")
	c := bs[0]
	x := 1
	fmt.Println(x<<(c-'a'+2), x<<c, x>>(c-'a'))
	var shift uint8 = 3
	fmt.Println(x << shift)

	var n uint64 = 1 << 40
	m := -8
	fmt.Println(x<<n, m>>n, uint32(1)<<n)
	m >>= n
	fmt.Println(m)
}
