// panic takes any value and recover() hands it back as an `any`: it
// prints as Go's %v, compares with ==, and type-asserts / type-switches
// to its dynamic type; a runtime error recovers as a runtime.Error. The
// last panic (an error) goes unrecovered: stderr starts with
// "panic: final", exit 2.
package main

import (
	"errors"
	"fmt"
)

var ErrBad = errors.New("bad input")

func describe() {
	r := recover()
	fmt.Println("recovered", r)
	if r == nil {
		fmt.Println("  nothing")
		return
	}
	if r == ErrBad {
		fmt.Println("  the ErrBad sentinel")
	}
	if r == "stop" {
		fmt.Println("  the stop string")
	}
	if s, ok := r.(string); ok {
		fmt.Println("  a string:", s+"!")
	}
	if _, ok := r.(error); ok {
		fmt.Println("  an error")
	}
	switch v := r.(type) {
	case int:
		fmt.Println("  int, doubled", v*2)
	case int64:
		fmt.Println("  int64", v)
	case bool:
		if v {
			fmt.Println("  bool true")
		}
	case float64:
		_ = v
		fmt.Println("  float64", r)
	}
}

func try(n int) {
	defer describe()
	if n == 0 {
		panic("stop")
	}
	if n == 1 {
		panic(21)
	}
	if n == 2 {
		panic(ErrBad)
	}
	if n == 3 {
		panic(int64(-4))
	}
	if n == 4 {
		panic(true)
	}
	if n == 5 {
		panic(1.5)
	}
	if n == 6 {
		s := []int{1, 2, 3}
		fmt.Println(s[n])
	}
	if n == 7 {
		panic(nil)
	}
}

func main() {
	for i := 0; i <= 8; i++ {
		try(i)
	}
	panic(errors.New("final"))
}
