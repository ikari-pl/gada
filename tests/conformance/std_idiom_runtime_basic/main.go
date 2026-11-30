package main

import (
	"fmt"
	"runtime"
)

func main() {
	fmt.Println(runtime.NumGoroutine() >= 1, runtime.GOOS != "", runtime.NumCPU() > 0)
}
