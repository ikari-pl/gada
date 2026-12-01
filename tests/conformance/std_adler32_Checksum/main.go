package main

import (
	"fmt"
	"hash/adler32"
)

func main() {
	x := adler32.Checksum([]byte("gada"))
	fmt.Println(x)
}
