package hierarchy

import (
	"slices"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
)

// forcedLevels ranks g as a forced hierarchy, which skips the checks for a
// source, a sink and a compact shape, and returns the level of each node.
func forcedLevels(t *testing.T, g *layoutgraph.Graph, nodes []*layoutgraph.Node) []int {
	t.Helper()
	h, err := new(Discovery).build(t.Context(), g, true, Candidates(g), nil)
	if err != nil {
		t.Fatal(err)
	}
	if h == nil {
		t.Fatal("forced hierarchy was not built")
	}
	levels := make([]int, len(nodes))
	for i, n := range nodes {
		levels[i] = h.Levels()[n]
	}
	return levels
}

// A two-way link between the first two steps of a flow has no arrow to rank
// by. Taking ready nodes in ID order, a hash of their names, pointed it from a
// to main when a had the lower ID. That put a on top and pushed main, b, c and
// d down a rank: five ranks for a four-rank flow. The link now leaves main,
// which has the longer chain of arrows ahead of it, however it is written.
func TestNeutralEdgeLeavesTheLongerChain(t *testing.T) {
	for _, written := range [][2]int{{1, 0}, {0, 1}} {
		// a has the lowest ID.
		const a, main, b, c, r, d = 0, 1, 2, 3, 4, 5
		g, nodes := newDirectedGraph(6, [][2]int{{main, b}, {a, c}, {b, c}, {b, r}, {c, d}, written})
		link := g.Edges[len(g.Edges)-1]
		link.SourceArrowhead = layoutgraph.TriangleArrowhead

		if levels, want := forcedLevels(t, g, nodes), []int{1, 0, 1, 2, 2, 3}; !slices.Equal(levels, want) {
			t.Fatalf("two-way link written %d <-> %d: levels of a, main, b, c, r, d are %v, want %v", written[0], written[1], levels, want)
		}
	}
}

// The second ranking is optional. When it runs out of budget, the component
// keeps the first ranking, in the ID order, instead of failing.
func TestNeutralEdgeKeepsTheIDOrderWhenTheSecondRankingRunsOut(t *testing.T) {
	const a, main, b, c, r, d = 0, 1, 2, 3, 4, 5
	g, nodes := newDirectedGraph(6, [][2]int{{main, b}, {a, c}, {b, c}, {b, r}, {c, d}, {main, a}})
	g.Edges[len(g.Edges)-1].SourceArrowhead = layoutgraph.TriangleArrowhead

	ranks, err := new(feedbackOrder).rankWithAlternativeLimit(t.Context(), g, false, 2)
	if err != nil {
		t.Fatalf("a second ranking out of budget failed the component: %v", err)
	}
	byNode := mapDAGToGraphLevels(g, ranks.nodeToLevel)
	levels := make([]int, len(nodes))
	for i, n := range nodes {
		levels[i] = byNode[n]
	}
	if want := []int{0, 1, 2, 3, 3, 4}; !slices.Equal(levels, want) {
		t.Fatalf("levels of a, main, b, c, r, d are %v, want the ID order's %v", levels, want)
	}
}

// Two-way links from a service to stores with no arrows of their own span one
// rank whichever way they point. The ID order then stays, which can put some
// stores above the service and some below instead of all on one row.
func TestNeutralEdgesKeepTheIDOrderWithoutAShorterRanking(t *testing.T) {
	// The ID order takes the first two stores before the service and the
	// last two after it.
	const store1, store2, balancer, first, second, service, queue, store3, store4 = 0, 1, 2, 3, 4, 5, 6, 7, 8
	g, nodes := newDirectedGraph(9, [][2]int{
		{balancer, first}, {balancer, second}, {balancer, service}, {first, queue}, {second, queue}, {service, queue},
		{service, store1}, {service, store2}, {service, store3}, {service, store4},
	})
	for _, link := range g.Edges[6:] {
		link.SourceArrowhead = layoutgraph.TriangleArrowhead
	}
	want := []int{0, 0, 0, 1, 1, 1, 2, 2, 2}
	if levels := preparedRankLevels(t, g, nodes); !slices.Equal(levels, want) {
		t.Fatalf("the ID order ranks %v, want %v", levels, want)
	}
	if levels := forcedLevels(t, g, nodes); !slices.Equal(levels, want) {
		t.Fatalf("levels %v, want the ID order's %v", levels, want)
	}
}
