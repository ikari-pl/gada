package main

import (
	"fmt"
	"strings"
)

func main() {
	x := strings.Split("a,b,c", ",")
	fmt.Println(len(x))
}
