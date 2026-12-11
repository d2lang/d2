package hierarchy

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// placeBoth lays the graph that build returns out with PlaceBound and, built
// again, with PlaceNested, and returns the shapes build returned for each.
func placeBoth(t *testing.T, build func() (*layoutgraph.Graph, map[layoutgraph.EntityID]int, []*layoutgraph.Node)) (bound, nested []*layoutgraph.Node) {
	t.Helper()
	g, order, bound := build()
	if _, _, err := PlaceBound(t.Context(), g, order, nil, map[*layoutgraph.Node]bool{}, true); err != nil {
		t.Fatal(err)
	}
	g, order, nested = build()
	if _, _, err := PlaceNested(t.Context(), g, order, map[*layoutgraph.Node]bool{}, true); err != nil {
		t.Fatal(err)
	}
	return bound, nested
}

// Only the bound placement orders a scope's blocks by the shapes outside the
// scope (see outsideInterfaces). PlaceNested also lays out diagrams without
// the keyword, which draw as they did before: there a and b keep the order
// they were written in, though a connects to a shape far right and b to one
// far left.
func TestPlaceNestedOrdersBlocksWithoutTheShapesOutside(t *testing.T) {
	bound, nested := placeBoth(t, func() (*layoutgraph.Graph, map[layoutgraph.EntityID]int, []*layoutgraph.Node) {
		g, order, add := nestedTestGraph()
		writeKeyword(g, nil)
		frame := add(nil, 400, 400)
		rankInside(g, frame, geo.Bottom)
		top, a, b := add(frame, 60, 60), add(frame, 60, 60), add(frame, 60, 60)
		west, east := add(nil, 60, 60), add(nil, 60, 60)
		west.TopLeft, east.TopLeft = geo.NewPoint(-1000, 600), geo.NewPoint(1000, 600)
		connectFixedHierarchyTestEdge(g, top, a)
		connectFixedHierarchyTestEdge(g, top, b)
		connectFixedHierarchyTestEdge(g, a, east)
		connectFixedHierarchyTestEdge(g, b, west)
		return g, order, []*layoutgraph.Node{a, b}
	})
	if bound[0].Center().X < bound[1].Center().X {
		t.Fatalf("the bound placement keeps a left of b, so this diagram tests nothing")
	}
	if a, b := nested[0], nested[1]; a.Center().X >= b.Center().X {
		t.Fatalf("a at %v stands right of b at %v", *a.TopLeft, *b.TopLeft)
	}
}

// A connection from a shape to a container around the shape's scope ends on
// that container's border, wherever the shape stands, so it gives the shape's
// block no side to stand on (see outsideInterfaces): b, connected to outer
// whose middle lies far up and right, stays where it was written, left of a.
func TestPlaceBoundLeavesOutConnectionsToContainersAround(t *testing.T) {
	g, order, add := nestedTestGraph()
	writeKeyword(g, nil)
	outer := add(nil, 3000, 600)
	rankInside(g, outer, geo.Bottom)
	frame := add(outer, 400, 400)
	rankInside(g, frame, geo.Bottom)
	top, b, a := add(frame, 60, 60), add(frame, 60, 60), add(frame, 60, 60)
	wide, sink := add(outer, 2000, 60), add(nil, 60, 60)
	outer.TopLeft, wide.TopLeft = geo.NewPoint(0, -2000), geo.NewPoint(900, -2000)
	connectFixedHierarchyTestEdge(g, top, b)
	connectFixedHierarchyTestEdge(g, top, a)
	connectFixedHierarchyTestEdge(g, frame, wide)
	connectFixedHierarchyTestEdge(g, b, outer)
	connectFixedHierarchyTestEdge(g, outer, sink)
	if _, _, err := PlaceBound(t.Context(), g, order, nil, map[*layoutgraph.Node]bool{}, true); err != nil {
		t.Fatal(err)
	}
	if b.Center().X >= a.Center().X {
		t.Fatalf("b at %v stands right of a at %v", *b.TopLeft, *a.TopLeft)
	}
}
