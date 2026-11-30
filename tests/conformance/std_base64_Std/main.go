package main

import (
	"fmt"
	"encoding/base64")

func main() {
	x := base64.StdEncoding.EncodeToString([]byte("gada"))
	fmt.Println(x)
}
