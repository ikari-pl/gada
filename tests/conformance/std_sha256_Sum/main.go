package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

func main() {
	x := sha256.Sum256([]byte("gada"))
	fmt.Println(hex.EncodeToString(x[:]))
}
