package main

import (
	"bytes"
	"fmt"
)

func main() {
	x := bytes.Contains([]byte("abc"), []byte("b"))
	if x {
		fmt.Println("yes")
	}
}
