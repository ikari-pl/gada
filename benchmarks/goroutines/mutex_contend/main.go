// mutex_contend: 8 goroutines take one mutex 200,000 times each to
// add to a shared counter.
package main

import (
	"fmt"
	"sync"
)

const goroutines = 8
const rounds = 200000

var mu sync.Mutex
var wg sync.WaitGroup
var counter int

func add() {
	for i := 0; i < rounds; i++ {
		mu.Lock()
		counter = counter + 1
		mu.Unlock()
	}
	wg.Done()
}

func main() {
	wg.Add(goroutines)
	for g := 0; g < goroutines; g++ {
		go add()
	}
	wg.Wait()
	fmt.Println(counter)
}
