// Shifts follow Go's 64-bit int wherever the result fits GADA's (for
// now 32-bit) int; a result that does not fit must trap, not wrap
// (docs/imperfections.md, "GADA int is 32 bits"). The trapping case is
// not exercised here: Go and GADA legitimately differ on it until
// ADR-0012 widens int.
package main

import "fmt"

func main() {
	x := 1
	n := 30
	fmt.Println(x << n)
	n = 40
	z := 0
	fmt.Println(z << n)
	y := 1 << 30
	n = 34
	fmt.Println(y << n)
	n = 64
	fmt.Println(x << n)
	m := -12345
	n = 40
	fmt.Println(m>>n, (-m)>>n)
	n = 3
	fmt.Println(m>>n, m<<n)
	k := 3
	k <<= 4
	k >>= 1
	fmt.Println(k, k&5, k|5, k^5, k&^5, ^k)
}
