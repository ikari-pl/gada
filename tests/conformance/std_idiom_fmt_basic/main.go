package main

import "fmt"

func main() {
	s := fmt.Sprintf("%d-%s-%.2f-%v-%x", 7, "x", 3.14159, true, 255)
	fmt.Printf("%s|%5d|%-4s|\n", s, 42, "ab")
	fmt.Println(fmt.Sprint("a", 1))
}
