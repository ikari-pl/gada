package main

import (
	"crypto/sha512"
	"encoding/hex"
	"fmt"
)

func main() {
	x := sha512.Sum512([]byte("gada"))
	fmt.Println(hex.EncodeToString(x[:]))
}
