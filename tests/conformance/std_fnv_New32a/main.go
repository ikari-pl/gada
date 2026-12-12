package main

import (
	"fmt"
	"hash/fnv"
)

func main() {
	x := fnv.New32a()
	fmt.Println(x.Sum32())
}
