// lang_recover_method_helper: a deferred interface call `hv.Handle()`.
// Alpha.Handle calls recover() itself and stops the first panic;
// Beta.Handle only calls a helper that calls recover(), which Go says
// returns nil (recover works only when called directly by the deferred
// function), so the second panic ends the program: "panic: boom",
// exit 2, and "after run" never prints. GADA once armed the recover
// token for every method named Handle, so the helper stopped it.
package main

import "fmt"

type Handler interface{ Handle() }

type Alpha struct{ n int }
type Beta struct{ n int }

func (a Alpha) Handle() {
	if r := recover(); r != nil {
		fmt.Println("Alpha recovered", r)
	}
}

func helper() {
	if r := recover(); r != nil {
		fmt.Println("helper recovered", r)
	}
}

func (bt Beta) Handle() {
	helper()
}

func run(hv Handler) {
	defer hv.Handle()
	panic("boom")
}

func main() {
	run(Alpha{1})
	run(Beta{1})
	fmt.Println("after run")
}
