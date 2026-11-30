package main

import (
	"encoding/binary"
	"fmt"
)

func main() {
	x := binary.BigEndian.Uint32([]byte{0, 0, 1, 2})
	fmt.Println(x)
}
