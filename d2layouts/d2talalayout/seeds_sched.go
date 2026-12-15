//go:build !scheduler.none

package d2talalayout

import (
	"sync"
	"sync/atomic"
)

const seedsRunConcurrently = true

// runParallelTasks executes fn(0..n-1) concurrently with the caller running
// index 0 directly and spawning n-1 goroutines for the rest.
func runParallelTasks(n int, fn func(int)) {
	if n <= 1 {
		for i := range n {
			fn(i)
		}
		return
	}
	var wg sync.WaitGroup
	wg.Add(n - 1)
	for i := 1; i < n; i++ {
		go func(idx int) {
			defer wg.Done()
			fn(idx)
		}(i)
	}
	// The caller may recover from a panic. Always join workers before
	// returning ownership of the source graph to it.
	defer wg.Wait()
	fn(0)
}

// attemptSeeds runs every seed on up to concurrency goroutines and passes each
// attempt to consider, on the caller's goroutine, in the order they finish.
func attemptSeeds(seeds []int64, concurrency int, run localSeedFunc, consider func(localSeedAttempt)) {
	if concurrency <= 1 || len(seeds) <= 1 {
		for i, seed := range seeds {
			consider(run(i, seed))
		}
		return
	}
	numWorkers := min(concurrency, len(seeds))
	var next atomic.Int64
	var remaining atomic.Int32
	remaining.Store(int32(numWorkers))
	results := make(chan localSeedAttempt, len(seeds))
	for range numWorkers {
		go func() {
			defer func() {
				if remaining.Add(-1) == 0 {
					close(results)
				}
			}()
			for {
				i := int(next.Add(1)) - 1
				if i >= len(seeds) {
					return
				}
				results <- run(i, seeds[i])
			}
		}()
	}
	for attempt := range results {
		consider(attempt)
	}
}
