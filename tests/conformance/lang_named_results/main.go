package main

import (
	"errors"
	"fmt"
)

func split(sum int) (x, y int) {
	x = sum * 4 / 9
	y = sum - x
	return
}

func single() (n int) {
	n = 5
	n *= 3
	return
}

func explicit() (n int) {
	n = 1
	return n + 41
}

func parse(s string) (v int, err error) {
	if s == "" {
		err = errors.New("empty")
		return
	}
	v = 10
	if s == "hello" {
		v = 5
	}
	return
}

func zeroes() (a int, s string, ok bool) {
	return
}

func override() (a, b int) {
	a = 1
	b = 2
	return a + 10, b + 20
}

// swapped returns its named results crossed over: the return values
// must be evaluated before either result is assigned.
func swapped() (a, b int) {
	a = 1
	b = 2
	return b, a
}

func early(n int) (res int, msg string) {
	res = n
	msg = "small"
	if n > 10 {
		msg = "big"
		return
	}
	res = n * 100
	return
}

func reuse() (v int, err error) {
	v, err = parse("abc")
	if err != nil {
		return
	}
	v, err = parse("")
	return
}

func redeclare() (err error) {
	n, err := parse("")
	if n == 0 {
		return
	}
	return nil
}

func accumulate(xs []int) (sum int) {
	for i := 0; i < len(xs); i++ {
		sum += xs[i]
	}
	return
}

func main() {
	x, y := split(17)
	fmt.Println(x, y)
	fmt.Println(single(), explicit())

	v, err := parse("hello")
	if err == nil {
		fmt.Println("parsed", v)
	}
	v, err = parse("")
	if err != nil {
		fmt.Println("parse error", v)
	}

	a, s, ok := zeroes()
	if !ok && s == "" {
		fmt.Println("zero", a)
	}

	fmt.Println(override())
	fmt.Println(swapped())

	r, m := early(3)
	fmt.Println(r, m)
	r, m = early(30)
	fmt.Println(r, m)

	v, err = reuse()
	if err != nil {
		fmt.Println("reuse error", v)
	}
	if err := redeclare(); err != nil {
		fmt.Println("redeclare kept the error")
	}
	fmt.Println(accumulate([]int{1, 2, 3, 4}))
}
