package main

import (
	"fmt"
	"strings"
)

func main() {
	x := strings.Contains("gada", "ad")
	if x {
		fmt.Println("yes")
	}
}
