package main

import "fmt"

func main() {
	x := fmt.Errorf("bad %d", 3)
	fmt.Println(x.Error())
}
