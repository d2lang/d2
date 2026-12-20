//go:build !scheduler.none

package routing

import "sync/atomic"

const flavorsRunConcurrently = true

// runRouteFlavors executes route(0) through route(n-1) concurrently and waits
// until all have returned. Spawning only flavors 1..n-1 and executing flavor 0
// on the caller goroutine eliminates one goroutine spawn, avoids parking the
// caller thread while flavor 0 runs, and cuts OS thread wakeups per routing pass.
func runRouteFlavors(n int, route func(i int)) {
	if n <= 0 {
		return
	}
	if n == 1 {
		route(0)
		return
	}
	var remaining atomic.Int32
	remaining.Store(int32(n - 1))
	done := make(chan struct{})
	for i := 1; i < n; i++ {
		go func(idx int) {
			defer func() {
				if remaining.Add(-1) == 0 {
					close(done)
				}
			}()
			route(idx)
		}(i)
	}
	route(0)
	<-done
}
