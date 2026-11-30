package main

import (
	"fmt"
	"io"
	"strings"
)

func main() {
	data, err := io.ReadAll(strings.NewReader("payload"))
	fmt.Println(string(data), err)
}
