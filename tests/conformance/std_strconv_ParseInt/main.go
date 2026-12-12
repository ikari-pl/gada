package main

import (
	"fmt"
	"strconv"
)

func main() {
	x, err := strconv.ParseInt("123", 10, 64)
	fmt.Println(x, err)
}
