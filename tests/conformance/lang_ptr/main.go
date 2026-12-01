package main

import "fmt"

type P struct{ X int }

func bump(p *P) { p.X++ }
func main()     { p := &P{X: 1}; bump(p); fmt.Println(p.X) }
