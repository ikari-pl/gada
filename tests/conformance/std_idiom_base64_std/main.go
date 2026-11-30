package main

import (
	"encoding/base64"
	"fmt"
)

func main() {
	s := base64.StdEncoding.EncodeToString([]byte("gada"))
	b, err := base64.StdEncoding.DecodeString(s)
	fmt.Println(s, string(b), err)
}
