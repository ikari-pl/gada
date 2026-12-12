package main

import "fmt"

type U = uint64

type I8 = int8

func double(x U) U {
	return x * 2
}

func main() {
	var big U = 1 << 63
	fmt.Println(double(big))
	fmt.Println(double(21))
	var s I8 = 127
	s++
	fmt.Println(s)
}
