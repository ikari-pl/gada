package main

import (
	"encoding/hex"
	"fmt"
)

func main() {
	x := hex.EncodeToString([]byte("ga"))
	fmt.Println(x)
}
