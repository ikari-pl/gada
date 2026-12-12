package main

import (
	"fmt"
	"time"
)

func main() {
	x := time.Duration(1500) * time.Millisecond
	fmt.Println(x.String())
}
