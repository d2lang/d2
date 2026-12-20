//go:build !wasm && !tinygo

package routing

// maxPooledRouteSearchNodes bounds a pooled search scratch (and an OVG line
// scratch) on native targets. Corpus OVGs reach ~41,000 nodes, whose 2-state
// Dijkstra queues can push ~82,000 entries; 131,072 keeps them pooled without
// leaking unbounded memory across calls.
const (
	maxPooledRouteSearchNodes = 131072
	maxHotSearchScratches     = 12
)
