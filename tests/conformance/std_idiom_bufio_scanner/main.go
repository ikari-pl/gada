package main

import (
	"bufio"
	"fmt"
	"strings"
)

func main() {
	sc := bufio.NewScanner(strings.NewReader("one\ntwo\n"))
	n := 0
	for sc.Scan() {
		fmt.Println(sc.Text())
		n = n + 1
	}
	fmt.Println(n)
}
