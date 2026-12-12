package main

import (
	"fmt"
	"strings"
)

func main() {
	x := strings.ReplaceAll("aXb", "X", "")
	fmt.Println(x)
}
