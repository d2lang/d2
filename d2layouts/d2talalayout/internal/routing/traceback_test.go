package routing

import (
	"slices"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestTracebackStopsAtFirstRepeatedNode(t *testing.T) {
	// Cross a word boundary and walk a cycle longer than the old linear scan.
	const n = 92
	a, b := layoutgraph.NewNode(1, 8, 8), layoutgraph.NewNode(2, 8, 8)
	a.TopLeft, b.TopLeft = geo.NewPoint(0, 0), geo.NewPoint(0, n*10)
	nodes := make([]*OVGNode, n)
	states := make([]searchNodeState, n)
	for i := range nodes {
		nodes[i] = &OVGNode{Point: geo.NewPoint(0, float64(i*10)), Index: i}
		states[i] = searchNodeState{verticalHop: int32(i - 1), horizontalHop: -1}
	}
	r := &ovgEdgeRouter{}
	for _, start := range []int{0, 3, 63, 64, 90} {
		touched := []uint64{^uint64(0), 1<<(n-64) - 1}
		if start > 0 {
			states[start].verticalHop = n - 1
		}
		got, err := r.bestRoute(t.Context(), a, b, nodes[0], nodes[n-1], nodes, states, touched, nil)
		if err != nil || !slices.Equal(got, nodes[start:]) {
			t.Fatalf("start %d: got %d nodes, error %v", start, len(got), err)
		}
		states[start].verticalHop = int32(start - 1)
	}
}
