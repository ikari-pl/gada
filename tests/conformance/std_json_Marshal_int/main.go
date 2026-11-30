package main

import (
	"encoding/json"
	"fmt"
)

func main() {
	x, err := json.Marshal(42)
	if err == nil {
		fmt.Println(string(x))
	}
}
