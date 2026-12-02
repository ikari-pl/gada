package main

import "fmt"

type Shape interface{ Area() int }

type Sq struct{ S int }

func (q Sq) Area() int { return q.S * q.S }

var total int

func init() {
	var s Shape = Sq{S: 3}
	total = s.Area()
}

func main() {
	fmt.Println(total)
}
