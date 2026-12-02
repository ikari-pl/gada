// The safeDiv idiom: a deferred function literal recovers a panic and
// sets the named results the caller sees. recover() stops a panic only
// when the deferred literal calls it directly, not from a literal the
// deferred one calls; deferred literals may read variables declared
// after the body's first statement.
package main

import "fmt"

func safeDiv(a, b int) (q, code int) {
	defer func() {
		if r := recover(); r != nil {
			q = 0
			code = 7
		}
	}()
	return a / b, 0
}

func guarded(s string) (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = "recovered: " + s
		}
	}()
	if s == "bad" {
		panic("bad input")
	}
	return "ok: " + s
}

func noPanic() int {
	x := 5
	defer func() {
		if r := recover(); r != nil {
			fmt.Println("never")
		}
	}()
	return x * 2
}

func tidy() (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = "tidy recovered"
		}
	}()
	func() {
		defer fmt.Println("inner defer")
		panic("x")
	}()
	return "unreached"
}

func late() {
	fmt.Println("late start")
	y := 2
	defer func() { fmt.Println("late deferred", y) }()
	y = 3
}

func main() {
	fmt.Println(safeDiv(6, 3))
	fmt.Println(safeDiv(1, 0))
	fmt.Println(guarded("fine"))
	fmt.Println(guarded("bad"))
	fmt.Println(noPanic())
	fmt.Println(tidy())
	late()
	func() {
		defer func() {
			r := recover()
			fmt.Println("inner recovered", r)
		}()
		panic("deep")
	}()
	defer func() {
		func() {
			r := recover()
			fmt.Println("helper", r)
		}()
		fmt.Println("direct", recover())
	}()
	var arr []int
	fmt.Println(arr[3])
}
