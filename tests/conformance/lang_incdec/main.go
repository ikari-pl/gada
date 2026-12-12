package main

import "fmt"

type P struct{ X, Y int }

func main() {
	n := 0
	n++
	n++
	n--
	fmt.Println(n)

	pt := P{X: 1, Y: 2}
	pt.X++
	pt.Y--
	fmt.Println(pt.X, pt.Y)

	a := []int{1, 2, 3}
	i := 1
	a[i]++
	a[2]--
	fmt.Println(a[0], a[1], a[2])

	m := map[int]int{1: 10}
	m[1]++
	m[2]--
	fmt.Println(m[1], m[2], len(m))

	f := 1.5
	f++
	f--
	f++
	if f == 2.5 {
		fmt.Println("float ok")
	}

	s := 0
	for j := 0; j < 4; j++ {
		s += j
	}
	fmt.Println(s)
}
