package main

import (
	"fmt"
	"hash/crc64"
)

func main() {
	x := crc64.Checksum([]byte("gada"), crc64.MakeTable(crc64.ISO))
	fmt.Println(x)
}
