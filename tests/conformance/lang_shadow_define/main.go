// A := that reads the name it shadows (x := x + 1, v := v, if x := x*2,
// v, ok := f(v)) initialises from the outer variable (review-tranche1).
package main

import (
	"fmt"
	"strconv"
)

type Pt struct{ A, B int }

func sw(p Pt) (q Pt, ok int) {
	q.A = p.B
	q.B = p.A
	ok = 1
	return
}

var g = 5

func headShadow() {
	g := g + 1
	fmt.Println(g)
}

func named() (q Pt, n int) {
	a := q.A + 1
	n = a
	return
}

func main() {
	x := 1
	if x > 0 {
		x := x + 10
		fmt.Println(x)
	}
	fmt.Println(x)
	s := []int{1, 2, 3}
	for _, v := range s {
		v := v * 2
		fmt.Println(v)
	}
	if x := x * 2; x > 1 {
		fmt.Println(x)
	}
	fmt.Println(x)
	v := Pt{A: 1, B: 2}
	if true {
		v, ok := sw(v)
		fmt.Println(v.A, v.B, ok)
	}
	fmt.Println(v.A, v.B)
	if true {
		a, b := 1, 2
		if true {
			a, b := b, a
			fmt.Println(a, b)
		}
		fmt.Println(a, b)
	}
	if true {
		y := strconv.Itoa(x)
		fmt.Println(y + "!")
	}
	fmt.Println(x + 1)
	headShadow()
	_, n := named()
	fmt.Println(n)
}
