package main

import (
	"fmt"
	"bytes")

func main() {
	x := bytes.ToUpper([]byte("abc"))
	fmt.Println(string(x))
}
