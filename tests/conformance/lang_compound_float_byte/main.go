// op= on float64 with an untyped integer constant (f += 2) and ++/op= on
// []byte elements, wrapping modulo 256 like Go's uint8 (review finding 7).
package main

import "fmt"

func main() {
	f := 1.5
	f += 2
	f -= 1
	f *= 2
	f /= 5
	if f == 1 {
		fmt.Println("float ok")
	}
	f++
	if f > 1.5 && f < 2.5 {
		fmt.Println("float inc ok")
	}
	bs := []byte("ab~")
	bs[0]++
	bs[1] += 2
	bs[1] -= 1
	bs[2] += 200
	bs[2] -= 200
	bs[0] = bs[0] + 1
	bs[1] |= 32
	bs[0] &^= 32
	fmt.Println(string(bs))
	z := []byte("~")
	z[0] += 200
	fmt.Println(string(z))
	z[0] *= 3
	z[0]--
	fmt.Println(string(z))
}
