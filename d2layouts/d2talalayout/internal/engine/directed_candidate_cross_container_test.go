package engine

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestHasHighFanDirectedHubIncludesSiblingContainerDescendants(t *testing.T) {
	g := layoutgraph.NewGraph()
	g.Directions[nil] = geo.Bottom

	upstream := layoutgraph.NewNode(1, 1200, 150)
	g.AddNewNodeToContainer(nil, upstream)

	hub := layoutgraph.NewNode(2, 120, 60)
	g.AddNewNodeToContainer(nil, hub)

	for i := 0; i < 10; i++ {
		leaf := layoutgraph.NewNode(layoutgraph.EntityID(10+i), 80, 40)
		g.AddNewNodeToContainer(upstream, leaf)
		g.Connect(leaf, hub).TargetArrowhead = layoutgraph.TriangleArrowhead
	}

	if !hasHighFanDirectedHub(g) {
		t.Fatalf("expected hasHighFanDirectedHub to detect 10-way fan-in from sibling container descendants")
	}

	// Edges escaping upward out of a directed sub-container must NOT qualify.
	gEsc := layoutgraph.NewGraph()
	outer := layoutgraph.NewNode(1, 500, 400)
	gEsc.AddNewNodeToContainer(nil, outer)
	gEsc.Directions[outer] = geo.Bottom

	innerHub := layoutgraph.NewNode(2, 100, 50)
	gEsc.AddNewNodeToContainer(outer, innerHub)

	for i := 0; i < 10; i++ {
		ext := layoutgraph.NewNode(layoutgraph.EntityID(20+i), 80, 40)
		gEsc.AddNewNodeToContainer(nil, ext)
		gEsc.Connect(ext, innerHub).TargetArrowhead = layoutgraph.TriangleArrowhead
	}

	if hasHighFanDirectedHub(gEsc) {
		t.Fatalf("expected hasHighFanDirectedHub to ignore edges escaping upward out of container scope")
	}
}
