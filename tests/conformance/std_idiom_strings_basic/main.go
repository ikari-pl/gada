package main

import (
	"fmt"
	"strings"
)

func main() {
	up := strings.ToUpper("gada")
	parts := strings.Split("a,b,c", ",")
	joined := strings.Join(parts, "-")
	rep := strings.ReplaceAll("aXbXc", "X", "")
	fmt.Println(up, len(parts), joined, rep, strings.Contains("gada", "ad"), strings.Repeat("ab", 2))
}
