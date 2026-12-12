package main

import "fmt"

// Receiving from a closed, drained channel must yield the element
// type's zero value (and ok == false in the comma-ok form), for
// unbuffered and buffered channels, plain and comma-ok receives,
// range loops and select. ok is printed through an if (Println of a
// bool is a later fmt item); chan string / chan struct do not build
// yet, so those element types are covered by the runtime's AUnit
// tests instead.
func status(ok bool) string {
	if ok {
		return "true"
	}
	return "false"
}

func sel(z chan int) {
	select {
	case y, ok := <-z:
		fmt.Println("select", y, status(ok))
	}
}

// recvr parks on c (nothing is ever sent) until closer closes it; the
// receiver woken by close must see the zero value too.
func recvr(c chan int, done chan int) {
	v, ok := <-c
	if !ok {
		done <- v + 100
	}
}

func closer(c chan int) {
	close(c)
}

func main() {
	c := make(chan int)
	close(c)
	u := <-c
	fmt.Println(u)
	w, ok := <-c
	if !ok {
		fmt.Println(w, "closed")
	}

	b := make(chan int, 3)
	b <- 7
	close(b)
	v1, ok1 := <-b
	fmt.Println(v1, status(ok1))
	v2, ok2 := <-b
	fmt.Println(v2, status(ok2))
	v3 := <-b
	fmt.Println(v3)

	n := 0
	r := make(chan int, 2)
	r <- 1
	r <- 2
	close(r)
	for x := range r {
		n += x
	}
	fmt.Println(n)

	z := make(chan int)
	close(z)
	sel(z)

	p := make(chan int)
	done := make(chan int)
	go recvr(p, done)
	go closer(p)
	res := <-done
	fmt.Println(res)
}
