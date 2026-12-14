package d2lib

import (
	"testing"

	"github.com/d2lang/d2/d2target"
)

// A port uses the opposite end of a branch to choose its side. The host
// endpoint that supplies this hint must stay attached to its routed wire.
func TestBranchPortKeepsHostAttached(t *testing.T) {
	for _, tc := range []struct {
		name, src, dst, connections string
	}{
		{"outgoing", "a", "b", "a -> b\n(a -> b)[0] -> x.p"},
		{"incoming", "a", "b", "a -> b\nx.p -> (a -> b)[0]"},
		{"reversed", "b", "a", "b <- a\nx.p <- (b <- a)[0]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testPortLayouts(t, "direction: right\n"+tc.connections+"\nx.p.shape: port", func(t *testing.T, d *d2target.Diagram) {
				portWire(t, d, tc.src, tc.dst)
			})
		})
	}
}
