package main

import (
	"fmt"
	"encoding/hex")

func main() {
	x := hex.EncodeToString([]byte("ga"))
	fmt.Println(x)
}
