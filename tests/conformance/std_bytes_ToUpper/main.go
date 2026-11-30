package main

import (
	"bytes"
	"fmt"
)

func main() {
	x := bytes.ToUpper([]byte("abc"))
	fmt.Println(string(x))
}
