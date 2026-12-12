// lang_go_from_helper in the interface-bearing layout, where the
// helpers live in a library-level package (Main_Types) and main in
// `procedure Main`: a goroutine spawned by a helper that returns before
// it runs, and one spawned from an immediately called literal in main.
package main

import "fmt"

type shape interface{ area() int }

type square struct{ side int }

func (s square) area() int { return s.side * s.side }

func worker(ch chan int, v int) { ch <- v + 1 }

func start(ch chan int, s shape) {
	go worker(ch, s.area())
}

func main() {
	ch := make(chan int)
	start(ch, square{side: 4})
	a := <-ch
	fmt.Println(a)

	func() { go worker(ch, 99) }()
	b := <-ch
	fmt.Println(b)
}
