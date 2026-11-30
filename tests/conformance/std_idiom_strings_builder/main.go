package main

import (
	"fmt"
	"strings"
)

func main() {
	var b strings.Builder
	b.WriteString("go")
	b.WriteString("ada")
	fmt.Println(b.String(), b.Len())
}
