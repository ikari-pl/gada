// wake: how long a parked goroutine takes to run again after the
// value it waits for is sent. The sender sleeps 200 microseconds
// before each send, so the receiver is parked and its worker is idle:
// this is the wake-up of a sleeping thread, not a hand-off between
// two running goroutines. Prints a histogram; each row counts the
// wake-ups that took less than the bound and no less than the row
// above. The output differs from run to run.
package main

import (
	"fmt"
	"time"
)

const samples = 5000
const buckets = 24

var sent time.Time

func receiver(c chan int, ack chan int, hist []int) {
	for i := 0; i < samples; i++ {
		v := <-c
		d := time.Since(sent)
		b := 0
		limit := 250 * time.Nanosecond
		for d >= limit && b < buckets-1 {
			limit = limit + limit
			b = b + 1
		}
		hist[b] = hist[b] + v
		ack <- 1
	}
}

func main() {
	c := make(chan int)
	ack := make(chan int)
	hist := []int{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	go receiver(c, ack, hist)
	for i := 0; i < samples; i++ {
		time.Sleep(200 * time.Microsecond)
		sent = time.Now()
		c <- 1
		v := <-ack
		if v != 1 {
			fmt.Println("bad ack")
		}
	}
	bound := 250
	for b := 0; b < buckets; b++ {
		if hist[b] > 0 {
			fmt.Println("under", bound, "ns:", hist[b])
		}
		bound = bound + bound
	}
}
