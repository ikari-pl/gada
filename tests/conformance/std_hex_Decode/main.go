package main

import (
	"encoding/hex"
	"fmt"
)

func main() {
	x, err := hex.DecodeString("6761")
	fmt.Println(string(x), err)
}
