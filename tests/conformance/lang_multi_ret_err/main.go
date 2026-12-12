package main

import "fmt"

import "errors"

func div(a, b int) (int, error) {
	if b == 0 {
		return 0, errors.New("div0")
	}
	return a / b, nil
}
func main() { q, err := div(4, 0); fmt.Println(q, err) }
