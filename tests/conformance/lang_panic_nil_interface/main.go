// lang_panic_nil_interface: panic with a nil error variable, and a
// re-panic of a nil recover() value, are panic(nil): Go 1.21+ panics
// with *runtime.PanicNilError ("panic called with nil argument"), so
// recover() never returns nil for them. GADA once boxed the nil
// interface as is, and the deferred recover() saw nil ("no panic").
// The last panic goes unrecovered: exit 2.
package main

import (
	"errors"
	"fmt"
)

var ErrUnused = errors.New("unused")

func show() {
	r := recover()
	if r == nil {
		fmt.Println("recovered nil: looks like no panic")
	} else {
		fmt.Println("recovered non-nil:", r)
	}
}

func f() {
	defer show()
	var e error
	panic(e)
}

func g() {
	defer show()
	panic(nil)
}

func h() {
	defer show()
	r := recover() // not deferred: nil
	panic(r)
}

func k() {
	defer show()
	panic(ErrUnused)
}

func main() {
	f()
	g()
	h()
	k()
	var e error
	panic(e)
}
