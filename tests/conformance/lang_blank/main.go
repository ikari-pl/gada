package main

import (
	"errors"
	"fmt"
)

var _ = initMarker()

func initMarker() int {
	return 1
}

func pair() (int, int) {
	return 3, 4
}

func three() (int, string, error) {
	return 7, "seven", errors.New("three")
}

func ignoreParam(_ int, b int) int {
	return b * 2
}

func noisy(n int) int {
	fmt.Println("noisy", n)
	return n
}

func main() {
	_, b := pair()
	fmt.Println(b)
	a, _ := pair()
	fmt.Println(a)
	_, _ = pair()

	n, _, err := three()
	if err != nil {
		fmt.Println("three", n)
	}
	_, s, _ := three()
	fmt.Println(s)

	var c int
	c, _ = pair()
	fmt.Println(c)
	_, c = pair()
	fmt.Println(c)

	_ = noisy(5)
	_ = c
	fmt.Println(ignoreParam(100, 21))

	x, y := 1, 2
	x, y = y, x
	fmt.Println(x, y)
	_, z := noisy(8), 9
	fmt.Println(z)
}
