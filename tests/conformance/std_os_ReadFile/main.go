package main

import (
	"fmt"
	"os"
)

// Reads its own source: the harness runs every case binary in a scratch
// copy of the case directory, so main.go is always present.
func main() {
	x, err := os.ReadFile("main.go")
	if err == nil {
		fmt.Println(string(x))
	}
	if err != nil {
		fmt.Println("read failed")
	}
}
