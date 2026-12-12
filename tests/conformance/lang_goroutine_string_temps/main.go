package main

import (
	"fmt"
	"runtime"
	"strings"
)

// Goroutines on the same worker yield while an expression holds string
// temporaries; each must get its own strings back.

func twice(s string, n int) string {
	runtime.Gosched()
	return strings.Repeat(s, n)
}

func worker(id int, res chan int) {
	bad := 0
	for i := 0; i < 50; i++ {
		if twice("xyz", id)+twice("q", id) != strings.Repeat("xyz", id)+strings.Repeat("q", id) {
			bad++
		}
		bs := []byte(twice("ab", 100*id))
		runtime.Gosched()
		if len(bs) != 200*id {
			bad++
		}
		for k, c := range bs {
			if k%2 == 0 && c != 'a' {
				bad++
			}
			if k%2 == 1 && c != 'b' {
				bad++
			}
		}
	}
	res <- bad
}

func main() {
	res := make(chan int)
	for i := 1; i <= 60; i++ {
		go worker(i, res)
	}
	for k := 0; k < 20; k++ {
		runtime.GC()
	}
	t := 0
	for i := 1; i <= 60; i++ {
		x := <-res
		t += x
	}
	fmt.Println("corrupted strings:", t)
}
