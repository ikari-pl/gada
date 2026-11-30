package main

import "fmt"

type Acc struct{ N int }

func main() {
	x := 100
	x += 7
	fmt.Println(x)
	x -= 10
	fmt.Println(x)
	x *= 3
	fmt.Println(x)
	x /= 4
	fmt.Println(x)
	x %= 7
	fmt.Println(x)

	y := -17
	y %= 5
	fmt.Println(y)
	y = -17
	y /= 5
	fmt.Println(y)

	b := 0xF0
	b &= 0x3C
	fmt.Println(b)
	b |= 0x01
	fmt.Println(b)
	b ^= 0xFF
	fmt.Println(b)
	b &^= 0x0F
	fmt.Println(b)
	b <<= 3
	fmt.Println(b)
	b >>= 2
	fmt.Println(b)

	neg := -64
	neg >>= 3
	fmt.Println(neg)
	neg <<= 2
	fmt.Println(neg)
	fmt.Println(^neg, 5&^3, 6|9, 6^3, 1<<10)

	k := 3
	k *= k + 1
	fmt.Println(k)

	a := Acc{N: 1}
	a.N += 41
	a.N <<= 1
	fmt.Println(a.N)

	xs := []int{1, 2, 3}
	xs[0] += 10
	xs[1] *= 5
	xs[2] -= xs[0]
	fmt.Println(xs[0], xs[1], xs[2])

	m := map[int]int{}
	m[1] += 5
	m[1] *= 3
	m[2] |= 6
	fmt.Println(m[1], m[2])

	fl := 2.0
	fl *= 1.5
	fl += 0.25
	fl /= 2.0
	fl -= 1.0
	if fl == 0.625 {
		fmt.Println("float ok")
	}

	s := "go"
	s += "-"
	s += "ada"
	fmt.Println(s)
}
