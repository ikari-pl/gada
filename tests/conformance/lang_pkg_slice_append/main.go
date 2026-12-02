// append to a package-level slice variable, from main and from a helper.
package main

import "fmt"

var log []int

func record(v int) { log = append(log, v) }

func main() {
	record(1)
	record(2)
	log = append(log, 3)
	fmt.Println(len(log), log[0], log[2])
}
