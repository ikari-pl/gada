package main

import (
	"encoding/hex"
	"fmt"
)

func main() {
	b, err := hex.DecodeString("6761")
	fmt.Println(string(b), err, hex.EncodeToString([]byte("ga")))
}
