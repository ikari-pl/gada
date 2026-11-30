package main

import (
	"fmt"
	"hash/crc32"
)

func main() {
	var x uint32
	x = crc32.ChecksumIEEE([]byte("gada"))
	fmt.Println(x)
}
