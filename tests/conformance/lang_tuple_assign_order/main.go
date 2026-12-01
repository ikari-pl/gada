// Go assigns a tuple in two phases: the index operands of the targets
// and the right-hand operands are evaluated first, then the stores run
// left to right (spec, "Assignment statements").
package main

import "fmt"

func two() (int, int) { return 1, 9 }

func main() {
	a := []int{0, 0, 0}
	i := 0
	i, a[i] = two()
	fmt.Println(i, a[0], a[1])

	j := 2
	j, a[j] = 0, 5
	fmt.Println(j, a[0], a[1], a[2])

	m := map[int]int{}
	k := 3
	k, m[k], a[k-2] = 7, 30, 4
	fmt.Println(k, m[3], m[7], a[1])

	x, y := 1, 2
	x, y = y, x
	fmt.Println(x, y)
}
