package main

import (
	"fmt"
	"net/http"
	"os"
)

func hello(w http.ResponseWriter, r *http.Request) {
	fmt.Fprintf(w, "hi %s", r.URL.Path)
}

func main() {
	http.HandleFunc("/", hello)
	if len(os.Args) > 5 {
		http.ListenAndServe(":0", nil)
	}
	fmt.Println("registered")
}
