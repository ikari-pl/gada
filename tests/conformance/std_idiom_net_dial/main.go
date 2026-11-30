package main

import (
	"fmt"
	"net"
	"os"
)

func main() {
	if len(os.Args) > 5 {
		c, err := net.Dial("tcp", "127.0.0.1:1")
		c.Write([]byte("x"))
		c.Close()
		fmt.Println(err)
	}
	fmt.Println("compiled")
}
