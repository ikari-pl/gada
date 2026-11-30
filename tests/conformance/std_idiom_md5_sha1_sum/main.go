package main

import (
	"crypto/md5"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
)

func main() {
	a := md5.Sum([]byte("x"))
	b := sha1.Sum([]byte("x"))
	fmt.Println(hex.EncodeToString(a[:]), hex.EncodeToString(b[:]))
}
