package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
)

func main() {
	if len(os.Args) > 5 {
		resp, err := http.Get("http://127.0.0.1:1/")
		body, err2 := io.ReadAll(resp.Body)
		resp.Body.Close()
		fmt.Println(resp.StatusCode, len(body), err, err2)
	}
	fmt.Println("compiled")
}
