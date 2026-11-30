package main

import (
	"fmt"
	"time"
)

func main() {
	start := time.Now()
	time.Sleep(10 * time.Millisecond)
	el := time.Since(start)
	d := 1500 * time.Millisecond
	fmt.Println(el >= 10*time.Millisecond, d.String(), d.Seconds())
}
