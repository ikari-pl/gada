// Go int is word-sized and wraps on overflow (ADR-0012): no trap, %
// truncates toward zero, MinInt / -1 == MinInt, shifts are defined for
// every count, and a division by zero is a run-time panic (exit 2).
package main

import "fmt"

func main() {
	x := 2147483647
	x = x + 1
	fmt.Println(x) // past 32 bits: int is 64-bit here
	max := 9223372036854775807
	max = max + 1
	fmt.Println(max)
	min := max
	min = min - 1
	fmt.Println(min)
	neg := -max
	fmt.Println(neg)
	m := 3037000500
	fmt.Println(m * m)
	a := -7
	b := 2
	fmt.Println(a/b, a%b, 7%-2, -7%-2)
	big := max
	minus1 := -1
	fmt.Println(big/minus1, big%minus1)
	h := 14695981039346656037 - 18446744073709551616 // FNV offset as int
	for _, c := range []int{104, 105} {
		h = h ^ c
		h = h * 1099511628211
	}
	fmt.Println(h)
	one := 1
	n := 40
	fmt.Println(one<<n, one<<63, one<<64, one<<n>>n)
	fmt.Println(-8>>1, a>>70, a<<62)
	fmt.Println(a&12, a|3, a^5, a&^4, ^a)
	s := 0
	s += 1 << 40
	s *= 1 << 30
	fmt.Println(s)
	zero := 0
	fmt.Println(5 / zero)
}
