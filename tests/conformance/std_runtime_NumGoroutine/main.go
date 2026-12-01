package main

import (
	"fmt"
	"runtime"
)

func main() {
	x := runtime.NumGoroutine()
	fmt.Println(x)
}
