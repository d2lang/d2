package d2talalayout

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
)

func TestHierarchyPlacementBudget(t *testing.T) {
	for _, tc := range []struct {
		nodes, edges, want int
	}{
		{8, 12, 5},          // All spacing, ordering and nested alternatives fit.
		{32, 64, 2},         // Several strategies share the same two full reroutes.
		{128, 256, 1},       // Even a costly graph keeps one alternative to its seed.
		{10_000, 50_000, 1}, // Cost arithmetic also fits on the wasm target.
	} {
		graph := &layoutgraph.Graph{Nodes: make([]*layoutgraph.Node, tc.nodes), Edges: make([]*layoutgraph.Edge, tc.edges)}
		budget := hierarchyPlacementBudget(graph)
		for i := 0; i < tc.want; i++ {
			if !budget.take() {
				t.Fatalf("%d nodes, %d edges: trial %d rejected", tc.nodes, tc.edges, i+1)
			}
		}
		if budget.take() {
			t.Fatalf("%d nodes, %d edges: admitted more than %d trials", tc.nodes, tc.edges, tc.want)
		}
	}
}
