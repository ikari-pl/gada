// worker_pool: 32 goroutines take 400,000 small jobs from one channel and
// answer on another.
package main

import "fmt"

const workers = 32
const jobCount = 400000

func worker(jobs chan int, results chan int) {
	for j := range jobs {
		s := 0
		for i := 0; i < 200; i++ {
			s = s + j*i%11
		}
		results <- s
	}
}

func feed(jobs chan int) {
	for j := 0; j < jobCount; j++ {
		jobs <- j
	}
	close(jobs)
}

func main() {
	jobs := make(chan int, 128)
	results := make(chan int, 128)
	for w := 0; w < workers; w++ {
		go worker(jobs, results)
	}
	go feed(jobs)
	total := 0
	for j := 0; j < jobCount; j++ {
		v := <-results
		total = total + v
	}
	fmt.Println(total)
}
