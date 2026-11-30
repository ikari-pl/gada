package main

import (
	"fmt"
	"hash/crc32"
	"hash/fnv"
)

func main() {
	c := crc32.ChecksumIEEE([]byte("gada"))
	h := fnv.New32a()
	h.Write([]byte("gada"))
	fmt.Println(c, h.Sum32())
}
