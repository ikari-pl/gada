package main

import (
	"errors"
	"fmt"
)

func main() {
	x := errors.New("boom")
	if x != nil {
		fmt.Println(x.Error())
	}
}
