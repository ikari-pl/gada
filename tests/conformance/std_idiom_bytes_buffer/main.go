package main

import (
	"bytes"
	"fmt"
)

func main() {
	var buf bytes.Buffer
	buf.WriteString("hello ")
	buf.Write([]byte("bytes"))
	fmt.Println(buf.String(), buf.Len(), bytes.Contains([]byte("abc"), []byte("b")), bytes.Equal([]byte("a"), []byte("a")))
}
