//go:build scheduler.none

package routing

const flavorsRunConcurrently = false

// runRouteFlavors routes the flavors one after another: a TinyGo build
// without a scheduler has no goroutines.
func runRouteFlavors(n int, route func(i int)) {
	for i := range n {
		route(i)
	}
}
