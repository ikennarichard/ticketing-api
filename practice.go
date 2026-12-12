package main

import (
	"fmt"
	"sync"
	"sync/atomic"
)

func main() {
	sem := make(chan struct{}, 10)
	var wg sync.WaitGroup
	var counter atomic.Int64

	for i := range 1000 {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()

			counter.Add(1)
			fmt.Printf("Goroutine %d done\n", i)
		})
	}
	wg.Wait()
	fmt.Printf("Final counter value: %d\n", counter.Load())
}
