package main

import "fmt"

const Greeting = "hello"
const Limit = 3
const Max int = 7
const Ratio = 2.5

const (
	A = iota
	B
	C
	_
	E
)

const (
	KB = 1 << (10 * (iota + 1))
	MB
)

const Neg = -4

var counter int
var name = "gada"
var (
	total       = 10
	scale   int = 2
	ratio       = 1.5
	flag    bool
	label   string
	squares = []int{1, 4, 9}
	table   = map[int]int{1: 100}
)
var start = seed() + Limit
var after = start * 2

func seed() int { return 40 }

func bump() {
	counter++
	total += Limit
}

func describe() string {
	return name + "/" + label
}

func main() {
	fmt.Println(Greeting, Limit, Max)
	fmt.Println(A, B, C, E, KB, MB)
	fmt.Println(Neg, 10-Neg, Limit*Neg)
	if Ratio*2 == 5.0 && Limit*1.5 == 4.5 {
		fmt.Println("float consts ok")
	}
	bump()
	bump()
	fmt.Println(counter, total, name, scale)
	name += "!"
	label = "x"
	fmt.Println(name, describe())
	if !flag {
		fmt.Println("flag is false")
	}
	if ratio == 1.5 {
		fmt.Println("ratio ok")
	}
	fmt.Println(squares[2], table[1], len(squares))
	squares[0] = counter
	table[2] = total
	fmt.Println(squares[0], table[2], len(table))
	fmt.Println(start, after)

	const local = 11
	x := local + Max
	fmt.Println(x)
}
