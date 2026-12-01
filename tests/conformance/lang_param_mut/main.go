package main

import "fmt"

func add(s []int, x int) []int { s = append(s, x); return s }
func main()                    { fmt.Println(len(add(nil, 1))) }
