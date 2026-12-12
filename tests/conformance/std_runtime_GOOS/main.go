package main

import (
	"fmt"
	"runtime"
)

func main() {
	x := runtime.GOOS
	fmt.Println(x)
}
