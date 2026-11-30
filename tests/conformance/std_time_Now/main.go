package main

import (
	"fmt"
	"time"
)

func main() {
	x := time.Now()
	y := x.Year()
	if y > 2000 {
		fmt.Println("yes")
	}
}
