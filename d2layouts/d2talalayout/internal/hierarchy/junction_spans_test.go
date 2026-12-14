package hierarchy

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
)

func TestJunctionSpansRankOnly(t *testing.T) {
	g, nodes := newDirectedGraph(4, [][2]int{{0, 1}, {0, 2}, {0, 3}})
	for i, name := range []string{"a", "b", "c", "d"} {
		nodes[i].D2ID = &name
		// Even a temporary append to an incident list would write here.
		nodes[i].Edges = slices.Grow(nodes[i].Edges, 1)
	}
	spans := [][2]string{
		{"b", "c"}, {"b", "c"}, {"c", "b"}, {"c", "d"},
		{"a", "b"}, {"d", "a"}, {"a", "a"}, {"other.b", "c"},
	}
	ctx := WithJunctionSpans(t.Context(), spans)
	clear(spans)
	for _, latest := range []bool{false, true} {
		for _, tc := range []struct {
			ctx  context.Context
			want []int
		}{
			{ctx, []int{0, 1, 2, 3}},
			{t.Context(), []int{0, 1, 1, 1}},
		} {
			ranks, err := rankDAGForPlacement(tc.ctx, g, latest)
			if err != nil {
				t.Fatal(err)
			}
			for i, node := range nodes {
				if got := ranks.nodeToLevel[node]; got != tc.want[i] {
					t.Fatalf("latest=%t: %s rank = %d, want %d", latest, *node.D2ID, got, tc.want[i])
				}
				if node.Edges[:cap(node.Edges)][len(node.Edges)] != nil {
					t.Fatal("ranking wrote to an incident edge list")
				}
			}
		}
		slices.Reverse(g.Nodes)
		slices.Reverse(g.Edges)
	}
	if len(g.Edges) != 3 {
		t.Fatalf("ranking changed graph edge count to %d", len(g.Edges))
	}
}

func TestJunctionSpansCycleFallback(t *testing.T) {
	g, nodes := newDirectedGraph(4, [][2]int{{0, 1}, {1, 2}, {0, 3}})
	for i, name := range []string{"a", "b", "c", "d"} {
		nodes[i].D2ID = &name
	}
	ctx := WithJunctionSpans(t.Context(), [][2]string{{"c", "d"}, {"d", "b"}})
	ranks, err := rankDAG(ctx, g)
	if err != nil {
		t.Fatal(err)
	}
	if ranks.levelCount != 3 || ranks.nodeToLevel[nodes[3]] != 1 {
		t.Fatalf("infeasible hints changed base levels: %v", ranks.nodeToLevel)
	}
	// The ordinary rank fits this limit. Repeated spans must still count
	// against it even though they reduce to the same pair of constraints.
	const budget = 1000
	if _, err := rankDAGWithLimit(t.Context(), g, budget); err != nil {
		t.Fatal(err)
	}
	many := WithJunctionSpans(t.Context(), slices.Repeat(junctionSpans(ctx), budget))
	if _, err := rankDAGWithLimit(many, g, budget); !errors.Is(err, limits.ErrOptimizationResourceLimit) {
		t.Fatalf("limit error = %v", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := rankDAG(canceled, g); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation error = %v", err)
	}

	// A cycle in the real DAG must still be reported.
	g.Connect(nodes[2], nodes[0]).TargetArrowhead = layoutgraph.TriangleArrowhead
	if _, err := rankDAG(ctx, g); !errors.Is(err, errRankCycle) {
		t.Fatalf("base graph cycle error = %v", err)
	}
}

func TestJunctionSpansDirectedScope(t *testing.T) {
	g := layoutgraph.NewGraph()
	group := layoutgraph.NewNode(1, 400, 250)
	group.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(nil, group)
	g.Directions[group] = geo.Right
	var nodes []*layoutgraph.Node
	for i, name := range []string{"group.a", "group.b", "group.c"} {
		node := layoutgraph.NewNode(layoutgraph.EntityID(i+2), 60, 40)
		node.D2ID = &name
		node.TopLeft = geo.NewPoint(float64(i)*100, 0)
		g.AddNewNodeToContainer(group, node)
		nodes = append(nodes, node)
	}
	g.Connect(nodes[0], nodes[1]).TargetArrowhead = layoutgraph.TriangleArrowhead
	g.Connect(nodes[0], nodes[2]).TargetArrowhead = layoutgraph.TriangleArrowhead
	ctx := WithJunctionSpans(t.Context(), [][2]string{{"group.b", "group.c"}})
	changed, err := PlaceDirectedScopes(ctx, g, nil, nil, DirectedScopeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !changed || nodes[1].TopLeft.X+nodes[1].Width >= nodes[2].TopLeft.X || len(g.Edges) != 2 {
		t.Fatalf("expected b before c with two real edges, got b=%v c=%v edges=%d", nodes[1].TopLeft, nodes[2].TopLeft, len(g.Edges))
	}
}
