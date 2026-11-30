package main

import (
	"fmt"
	"strconv"
)

func main() {
	x, err := strconv.Atoi("123")
	if err == nil {
		fmt.Println(x)
	}
}
