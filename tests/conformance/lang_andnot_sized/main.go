package main

import "fmt"

func main() {
	var f int8 = -16
	fmt.Println(f &^ -8)
	var g int16 = 1000
	fmt.Println(g &^ 7)
	var h uint16 = 0xffff
	fmt.Println(h &^ 0x0f)
	var i int = -1
	fmt.Println(i &^ 1)
	f &^= 4
	fmt.Println(f)
}
