// lang_chan_closed_panic: a send on a closed channel and a second close
// are Go run-time panics with Go's own text: a deferred recover() stops
// them and sees "send on closed channel" / "close of closed channel".
// The last send goes unrecovered: "panic: send on closed channel",
// exit 2. GADA once raised a channel-internal exception that recover()
// could not stop, with GADA-internal text.
package main

import "fmt"

func show() { fmt.Println("rec:", recover()) }

func sendClosed() {
	defer show()
	c := make(chan int, 1)
	close(c)
	c <- 1
}

func closeTwice() {
	defer show()
	c := make(chan int, 1)
	close(c)
	close(c)
}

func main() {
	sendClosed()
	closeTwice()
	c := make(chan int)
	close(c)
	c <- 2
}
