package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

func main() {
	h := sha256.New()
	h.Write([]byte("hello "))
	h.Write([]byte("gada"))
	fmt.Println(hex.EncodeToString(h.Sum(nil)))
}
