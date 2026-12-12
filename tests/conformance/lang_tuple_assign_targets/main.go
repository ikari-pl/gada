// A tuple assignment evaluates the index operands of every target before
// any store, even when an earlier target is a field or an element that a
// later index reads (spec, "Assignment statements"): p.X, ps[p.X] = 1, 7
// stores into the old ps[p.X].
package main

import "fmt"

type Pt struct{ X, Y int }

func two() (int, int) { return 1, 5 }

func main() {
	p := Pt{0, 1}
	ps := []int{0, 0}
	p.X, ps[p.X] = 1, 7
	fmt.Println(p.X, ps[0], ps[1])

	a := []int{0, 0}
	a[0], a[a[0]] = 1, 5
	fmt.Println(a[0], a[1])

	b := []int{0, 0}
	b[0], b[b[0]] = two()
	fmt.Println(b[0], b[1])

	q := Pt{0, 1}
	qs := []int{0, 0}
	q.X, qs[q.X] = two()
	fmt.Println(q.X, qs[0], qs[1])

	m := map[int]int{0: 1}
	k := 0
	m[k], a[m[k]] = 0, 9
	fmt.Println(m[0], a[0], a[1])

}
