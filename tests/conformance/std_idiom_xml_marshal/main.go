package main

import (
	"encoding/xml"
	"fmt"
)

type Item struct {
	Name string `xml:"name"`
}

func main() {
	out, err := xml.Marshal(Item{Name: "ada"})
	fmt.Println(string(out), err)
}
