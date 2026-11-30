package main

import "fmt"

func main() {
	s := []int{1, 2, 3}
	t := 0
	for _, v := range s {
		t = t + v
	}
	fmt.Println(t)
}
