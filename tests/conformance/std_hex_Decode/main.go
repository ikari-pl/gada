package main

import (
	"fmt"
	"encoding/hex")

func main() {
	x, err := hex.DecodeString("6761")
	fmt.Println(string(x), err)
}
