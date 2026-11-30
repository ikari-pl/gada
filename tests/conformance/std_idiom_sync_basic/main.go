package main

import (
	"fmt"
	"sync"
)

var mu sync.Mutex
var total int

func add(wg *sync.WaitGroup) {
	mu.Lock()
	total = total + 1
	mu.Unlock()
	wg.Done()
}

func main() {
	var wg sync.WaitGroup
	wg.Add(2)
	go add(&wg)
	go add(&wg)
	wg.Wait()
	fmt.Println(total)
}
