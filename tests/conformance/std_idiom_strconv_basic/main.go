package main

import (
	"fmt"
	"strconv"
)

func main() {
	s := strconv.Itoa(42)
	n, err := strconv.Atoi("123")
	f := strconv.FormatFloat(1.5, 'f', 2, 64)
	b, err2 := strconv.ParseBool("true")
	fmt.Println(s, n, err, f, b, err2, strconv.Quote("hi"))
}
