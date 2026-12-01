package main

import "fmt"

func half(n int) int { return n / 2 }

func classify(n int) int {
	if r := n % 3; r == 0 {
		return 3
	} else if q := n % 5; q == 0 {
		return 5
	} else {
		w := r + q
		return w * 100
	}
}

func main() {
	fmt.Println("start")
	x := 10
	fmt.Println(x)
	y := x * 2
	s := "a" + "b"
	fmt.Println(y, s)

	if x > 5 {
		z := x + y
		fmt.Println(z)
		z++
		w := z * 2
		fmt.Println(w)
	} else {
		z := "no"
		fmt.Println(z)
	}

	if h := half(x); h > 3 {
		fmt.Println("half", h)
	} else {
		fmt.Println("small", h)
	}
	if v := half(3); v > 3 {
		fmt.Println("big", v)
	} else if u := v + 100; u > 50 {
		fmt.Println("u", u, v)
	}
	if x = 7; x > 5 {
		fmt.Println("assigned in head", x)
	}

	total := 0
	for i := 0; i < 3; i++ {
		sq := i * i
		total += sq
		x := sq + 1
		fmt.Println(i, sq, x)
	}
	fmt.Println(total, x)

	m := map[int]int{4: 5}
	for k, v := range m {
		d := k + v
		fmt.Println("range", d)
	}

	n := half(x) + half(y)
	fmt.Println(n)
	fmt.Println(classify(9), classify(10), classify(7))

	var later int
	later = 3
	var k2 = 4
	fmt.Println(later + k2)
}
