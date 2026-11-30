package main

import (
	"fmt"
	"os"
)

func main() {
	err := os.WriteFile("probe.txt", []byte("x"), 0644)
	data, err2 := os.ReadFile("probe.txt")
	err3 := os.Remove("probe.txt")
	fmt.Println(err, string(data), err2, err3, len(os.Args) > 0, os.Getenv("GADA_NOPE") == "")
}
