// lang_slice_bounds: Go's bounds rules for reslicing and indexing, and
// the runtime-error text a deferred recover() sees. s[lo:hi] may reach
// past len(s) up to cap(s); beyond that, or with lo > hi or a negative
// bound, it panics. GADA once let s[1:7] on a 3-element slice succeed
// (a view past the backing array) and reported every bounds and
// negative-shift error as "range check failed". The last reslice goes
// unrecovered: exit 2.
package main

import "fmt"

func show() { fmt.Println("rec:", recover()) }

func slc(lo, hi int) {
	defer show()
	s := []int{1, 2, 3}
	t := s[lo:hi]
	fmt.Println("len", len(t), "cap", cap(t))
}

func within() {
	defer show()
	s := []int{1, 2, 3, 4, 5}
	u := s[0:2]
	t := u[1:4]
	fmt.Println("within cap: len", len(t), "cap", cap(t))
}

func idx(n int) {
	defer show()
	s := []int{1, 2, 3}
	fmt.Println(s[n])
}

func shift(n int) {
	defer show()
	fmt.Println(1 << n)
}

func past(n int) int {
	s := []int{1, 2, 3}
	t := s[1:n]
	return len(t)
}

func main() {
	slc(1, 5)
	slc(2, 1)
	slc(4, 4)
	slc(0, 3)
	within()
	idx(-1)
	idx(3)
	shift(-1)
	shift(3)
	fmt.Println(past(7))
}
