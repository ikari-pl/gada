package main

import "fmt"

func main() {
	s := 0
	for i := 0; i < 4; i++ {
		s += i
	}
	fmt.Println(s)
}
