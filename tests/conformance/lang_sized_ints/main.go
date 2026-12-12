// Sized signed integers (int8, int16, int32, int64) declare, compute,
// wrap, compare, shift and print as Go's do (ADR-0012).
package main

import "fmt"

type Pair struct {
	A int16
	B int64
}

func add8(x, y int8) int8 { return x + y }

func main() {
	var a int8 = 127
	a++
	fmt.Println(a)
	var b int8 = -128
	b--
	fmt.Println(b, add8(100, 100), -b)
	var m int8 = -128
	fmt.Println(m, m/-1, m%-1)
	var c int16 = 300
	c *= 300
	fmt.Println(c)
	var d int32 = 2147483647
	d += 1
	fmt.Println(d, d>>31, d>>40)
	var e int64 = 1
	e <<= 62
	fmt.Println(e, e*4, e<<1)
	var f int32 = -7
	fmt.Println(f/2, f%2, f&12, f|3, f^5, f&^4, ^f)
	xs := []int64{1 << 40, -1, 3}
	var sum int64
	for _, x := range xs {
		sum += x
	}
	fmt.Println(sum, len(xs))
	p := Pair{A: 32767, B: -9223372036854775808}
	p.A++
	p.B--
	fmt.Println(p.A, p.B)
	const k int16 = 1000
	g := k
	g *= 40
	fmt.Println(g, k)
	if a < 0 && c != 0 {
		fmt.Println("compare ok")
	}
	var n int16 = 3
	for i := range n {
		fmt.Println(i)
	}
	var shift uint8 = 3
	fmt.Println(e>>shift, f<<shift)
}
