package main

import (
	"encoding/xml"
	"fmt"
)

func main() {
	x, err := xml.Marshal(42)
	fmt.Println(string(x), err)
}
