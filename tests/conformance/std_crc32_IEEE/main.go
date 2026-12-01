package main

import (
	"fmt"
	"hash/crc32"
)

func main() {
	x := crc32.ChecksumIEEE([]byte("gada"))
	fmt.Println(x)
}
