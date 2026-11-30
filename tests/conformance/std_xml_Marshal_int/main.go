package main

import (
	"fmt"
	"encoding/xml")

func main() {
	x, err := xml.Marshal(42)
	fmt.Println(string(x), err)
}
