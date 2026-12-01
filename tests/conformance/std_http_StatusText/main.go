package main

import (
	"fmt"
	"net/http"
)

func main() {
	x := http.StatusText(404)
	fmt.Println(x)
}
