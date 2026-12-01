// Named results of struct, slice and map type start at Go's zero value,
// and an out actual that the call also reads (v, r = sw(v)) does not
// alias the callee's result (review-tranche1, blocker).
package main

import "fmt"

type Pt struct{ X, Y int }

type Big struct{ A, B, C, D, E, F, G, H int }

func f(k int) (q Pt, s string, ok bool) {
	if k > 0 {
		q.X = k
		ok = true
	}
	return
}

func evens(n int) (out []int, cnt int) {
	for i := range n {
		if i%2 == 0 {
			out = append(out, i)
			cnt++
		}
	}
	return
}

func sw(p Big) (q Big, ok int) {
	q.A = p.H
	q.H = p.A
	ok = 1
	return
}

func one() (q Pt) {
	q.X = 1
	return
}

func mk() (m map[int]int, n int) {
	n = len(m)
	return
}

func main() {
	a, s, ok := f(0)
	fmt.Println(a.X, a.Y, s)
	if ok {
		fmt.Println("ok")
	}
	o := []int{100, 200, 300}
	c := 0
	o, c = evens(3)
	fmt.Println(len(o), c)
	for _, x := range o {
		fmt.Println(x)
	}
	v := Big{A: 5, B: 3, H: 9}
	r := 0
	v, r = sw(v)
	fmt.Println(v.A, v.B, v.H, r)
	q := one()
	fmt.Println(q.X, q.Y)
	var z Pt
	fmt.Println(z.X, z.Y)
	m, n := mk()
	fmt.Println(len(m), n)
	redecl()
}

func g(p Big) (Big, int) {
	return p, p.A + p.H
}

func fwd(p Big) (q Big, n int) {
	q.B = 7
	return sw(q)
}

func redecl() {
	w := Big{A: 1, H: 2}
	w, k := sw(w)
	fmt.Println(w.A, w.H, k)
	w, k = g(w)
	fmt.Println(w.A, w.H, k)
	u, k2 := fwd(w)
	fmt.Println(u.A, u.B, u.H, k2)
}
