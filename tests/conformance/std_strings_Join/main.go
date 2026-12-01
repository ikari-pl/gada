package main

import (
	"fmt"
	"strings"
)

func main() {
	x := strings.Join([]string{"a", "b"}, "-")
	fmt.Println(x)
}
