// lang_loop_min_end: a counting loop whose end is the minimum of its
// kind never runs in Go. The Ada `for` range ends at `End - 1`, which
// wraps for that end, so the loop must be guarded by `Start < End`
// (signed kinds as well as unsigned ones).
package main

import "fmt"

func main() {
	var e int8 = -128
	cnt := 0
	for i := int8(0); i < e; i++ {
		cnt++
	}
	fmt.Println(cnt)

	var m int = -9223372036854775807 - 1
	cnt = 0
	for i := 0; i < m; i++ {
		cnt++
		if cnt > 5 {
			break
		}
	}
	fmt.Println(cnt)

	cnt = 0
	for i := 0; i < -9223372036854775808; i++ {
		cnt++
		if cnt > 5 {
			break
		}
	}
	fmt.Println(cnt)

	var w int32 = -2147483648
	cnt = 0
	for i := int32(-3); i < w; i++ {
		cnt++
		if cnt > 5 {
			break
		}
	}
	fmt.Println(cnt)

	// The guard keeps ordinary loops intact.
	n := 4
	sum := 0
	for i := -2; i < n; i++ {
		sum += i
	}
	fmt.Println(sum)
}
