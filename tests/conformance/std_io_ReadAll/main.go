package main

import (
	"fmt"
	"io"
	"strings"
)

func main() {
	x, err := io.ReadAll(strings.NewReader("p"))
	if err == nil {
		fmt.Println(string(x))
	}
}
