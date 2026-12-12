package main

import (
	"fmt"
	"net"
)

func main() {
	x := net.ParseIP("127.0.0.1")
	fmt.Println(x.String())
}
