// A select receive that binds its value (case v := <-ch, case v, ok :=
// <-ch, case _, ok := <-ch) reads the received value inside its branch
// (review round 2: the binding read a hidden name that no longer
// existed, so every such select failed to build). ok is printed through
// an if because Println of a bool belongs to the later fmt item.
package main

import "fmt"

func try(ch chan int) {
	select {
	case v := <-ch:
		fmt.Println("recv", v)
	default:
		fmt.Println("default")
	}
}

func tryOK(ch chan int) {
	select {
	case v, ok := <-ch:
		if ok {
			fmt.Println("recv", v, "ok")
		} else {
			fmt.Println("recv", v, "closed")
		}
	default:
		fmt.Println("default")
	}
}

func onlyOK(ch chan int) {
	select {
	case _, ok := <-ch:
		if ok {
			fmt.Println("ok")
		} else {
			fmt.Println("closed")
		}
	default:
		fmt.Println("default")
	}
}

func main() {
	ch := make(chan int, 2)
	try(ch)
	ch <- 7
	try(ch)
	ch <- 8
	tryOK(ch)
	ch <- 9
	onlyOK(ch)
	close(ch)
	tryOK(ch)
	onlyOK(ch)
}
