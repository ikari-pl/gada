// Unsigned integers (uint, uint16, uint32, uint64, uintptr) are
// modular: they wrap on overflow and underflow, divide and shift as
// unsigned, and print their full range (ADR-0012).
package main

import "fmt"

func fnv32a(bs []byte) uint32 {
	h := uint32(2166136261)
	for _, c := range bs {
		h ^= uint32(c)
		h *= 16777619
	}
	return h
}

func main() {
	var a uint64 = 0
	a--
	fmt.Println(a, a+2)
	var b uint32 = 4000000000
	b += 500000000
	fmt.Println(b, b/3, b%7)
	var c uint16 = 65535
	c++
	fmt.Println(c)
	var u uint = 18446744073709551615
	fmt.Println(u, u>>63, u<<63, -u)
	var p uintptr = 4096
	p = p*2 + 1
	fmt.Println(p)
	fmt.Println(^uint32(0), ^b)
	x := uint64(1) << 63
	fmt.Println(x, x>>1, x&^(1<<63))
	fmt.Println(fnv32a([]byte("hello")), fnv32a([]byte("")))
	var n uint32
	for i := uint32(0); i < n; i++ {
		fmt.Println("never")
	}
	for i := uint32(0); i < 3; i++ {
		fmt.Println(i * 4000000000)
	}
	var zero uint64
	if zero-1 > zero {
		fmt.Println("wrapped")
	}
}
