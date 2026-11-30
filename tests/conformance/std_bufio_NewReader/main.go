package main

import (
	"bufio"
	"fmt"
	"strings"
)

func main() {
	x := bufio.NewReader(strings.NewReader("line\n"))
	s, err := x.ReadString('\n')
	if err == nil {
		fmt.Println(s)
	}
}
