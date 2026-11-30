package main

import (
	"encoding/binary"
	"fmt"
)

func main() {
	buf := make([]byte, 4)
	binary.BigEndian.PutUint32(buf, 258)
	fmt.Println(buf[2], buf[3], binary.LittleEndian.Uint16([]byte{1, 2}))
}
