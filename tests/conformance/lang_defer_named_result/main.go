// A deferred function literal that assigns a named result changes what
// the caller sees, for a single named result and for several; `return v`
// stores v in the result before the deferred calls run.
package main

import (
	"errors"
	"fmt"
)

func double() (n int) {
	defer func() { n *= 2 }()
	return 21
}

func bare() (n int) {
	defer func() { n += 1 }()
	n = 41
	return
}

func label() (s string) {
	defer func() { s = s + "!" }()
	s = "hi"
	return s + " there"
}

func pair() (a, b int) {
	defer func() {
		a, b = b, a
	}()
	return 1, 2
}

func check(fail bool) (v int, err error) {
	defer func() {
		if err != nil {
			v = -1
		}
	}()
	if fail {
		return 10, errors.New("failed")
	}
	return 10, nil
}

func order() (n int) {
	defer func() { n = n*10 + 1 }()
	defer func() { n = n*10 + 2 }()
	return 3
}

func argSnapshot() (n int) {
	x := 1
	defer func(v int) { n = v*100 + x }(x)
	x = 2
	return 0
}

func literal() int {
	res := func() (r int) {
		defer func() { r++ }()
		return 1
	}()
	return res
}

func main() {
	fmt.Println(double())
	fmt.Println(bare())
	fmt.Println(label())
	fmt.Println(pair())
	v, err := check(false)
	if err == nil {
		fmt.Println(v, "no error")
	}
	v, err = check(true)
	fmt.Println(v, err.Error())
	fmt.Println(order())
	fmt.Println(argSnapshot())
	fmt.Println(literal())
}
