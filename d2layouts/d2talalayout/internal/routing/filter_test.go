package routing

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
)

func TestFilterEdgeAncestorsOwnsRoutingObstaclePolicy(t *testing.T) {
	graph := layoutgraph.NewGraph()
	ancestor := layoutgraph.NewNode(1, 100, 100)
	from := layoutgraph.NewNode(2, 10, 10)
	to := layoutgraph.NewNode(3, 10, 10)
	unrelated := layoutgraph.NewNode(4, 10, 10)
	invisible := layoutgraph.NewNode(5, 10, 10)
	invisible.IsInvisible = true
	graph.AddNewNodeToContainer(nil, ancestor)
	graph.AddNewNodeToContainer(ancestor, from)
	graph.AddNewNodeToContainer(nil, to)
	graph.AddNewNodeToContainer(nil, unrelated)
	graph.AddNewNodeToContainer(nil, invisible)
	edge := graph.Connect(from, to)
	nodes := layoutgraph.Nodes{ancestor, from, to, unrelated, invisible}

	want := layoutgraph.Nodes{from, to, unrelated}
	if got := filterEdgeAncestors(edge, nodes); !slices.Equal(got, want) {
		t.Fatalf("filtered nodes = %v, want %v", got, want)
	}

	guard, err := newRouteWorkGuard(context.Background(), "ancestor filter", uint64(len(nodes)))
	if err != nil {
		t.Fatal(err)
	}
	got, err := filterEdgeAncestorsGuarded(edge, nodes, guard)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("guarded filtered nodes = %v, want %v", got, want)
	}

	limited, err := newRouteWorkGuard(context.Background(), "ancestor filter", uint64(len(nodes)-1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := filterEdgeAncestorsGuarded(edge, nodes, limited); !errors.Is(err, errRouteStageWorkLimit) {
		t.Fatalf("limited ancestor filter error = %v, want route-stage work limit", err)
	}
}

// filterEdgeAncestors is the unguarded reference for filterEdgeAncestorsGuarded.
func filterEdgeAncestors(edge *layoutgraph.Edge, nodes layoutgraph.Nodes) (nonAncestors layoutgraph.Nodes) {
	for _, node := range nodes {
		if node != edge.From && node != edge.To &&
			(node.IsInvisible || edge.From.IsDescendantOf(node) || edge.To.IsDescendantOf(node)) {
			continue
		}
		nonAncestors = append(nonAncestors, node)
	}
	return nonAncestors
}
