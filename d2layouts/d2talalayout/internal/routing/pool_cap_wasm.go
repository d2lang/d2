//go:build wasm || tinygo

package routing

// maxPooledRouteSearchNodes bounds a pooled search scratch (and an OVG line
// scratch) on wasm/TinyGo targets where sync.Pool does not evict entries.
const (
	maxPooledRouteSearchNodes = 8192
	maxHotSearchScratches     = 0
)
