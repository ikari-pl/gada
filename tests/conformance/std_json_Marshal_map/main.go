package main

import (
	"fmt"
	"encoding/json")

func main() {
	x, err := json.Marshal(map[string]int{"a": 1})
	fmt.Println(string(x), err)
}
