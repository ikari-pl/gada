// User identifiers spelled like the emitter's hidden temporaries
// (loop indices and cursors, multi-value temps, discards) keep their
// own values (review-tranche1, finding 5).
package main

import "fmt"

func pair(a int) (int, int) { return a, a + 1 }

func main() {
	index_1 := 100
	count_1 := 7
	range_1 := 3
	gada_Out_1 := 40
	gada_Par_2 := 50
	Discard_1 := 60
	for i := range 3 {
		fmt.Println(i + index_1 + count_1)
	}
	s := []int{1, 2}
	for i, v := range s {
		fmt.Println(i, v, range_1, index_1)
	}
	m := map[int]int{1: 2}
	for k, v := range m {
		fmt.Println(k, v, gada_Out_1)
	}
	a := []int{0, 0}
	x, y := 0, 0
	x, a[x] = pair(gada_Out_1)
	y, x = x, gada_Par_2
	_, _ = pair(Discard_1)
	fmt.Println(x, y, a[0], gada_Out_1, gada_Par_2, Discard_1)
}
