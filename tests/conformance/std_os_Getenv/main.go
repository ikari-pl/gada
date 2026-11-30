package main

import (
	"fmt"
	"os"
)

func main() {
	x := os.Getenv("GADA_PROBE")
	fmt.Println(x)
}
