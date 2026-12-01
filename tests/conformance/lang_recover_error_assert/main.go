// lang_recover_error_assert: a recovered runtime error asserted to
// `error` (comma-ok and type switch) in a program that never imports
// errors. GADA once failed to build it: the assertion names
// Gada.Std.Errors.Error_Access, but nothing added its with-clause.
package main

import "fmt"

func catch() {
	r := recover()
	_, ok := r.(error)
	if ok {
		fmt.Println("an error")
	}
	switch r.(type) {
	case error:
		fmt.Println("switch: error")
	case string:
		fmt.Println("switch: string")
	}
}

func f() {
	defer catch()
	var s []int
	_ = s[1]
}

func g() {
	defer catch()
	panic("text")
}

func main() {
	f()
	g()
	fmt.Println("end")
}
