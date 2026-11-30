package main

import (
	"fmt"
	"os"
)

func main() {
	x, err := os.ReadFile("go.mod")
	if err == nil {
		fmt.Println(string(x))
	}
}
