package routing

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestBalanceRegularEdgesEmptyBatchIntersectionDoesNotLoop(t *testing.T) {
	// Two regular edges with collinear vertical middle segments at X=100 whose
	// own obstacle-bounded horizontal movement ranges are disjoint:
	// e1's segment is boxed tightly to [90, 100] (between blockerLeft1 and blockerRight1)
	// while e2's segment is boxed tightly to [100, 110] (between blockerLeft2 and blockerRight2).
	// Their combined batch intersection is [100, 100] (batchLo >= batchHi).
	// BalanceEdgeSegments must lock the infeasible batch and terminate cleanly.
	g := layoutgraph.NewGraph()
	addNode := func(id layoutgraph.EntityID, x, y, w, h float64) *layoutgraph.Node {
		n := layoutgraph.NewNode(id, w, h)
		n.TopLeft = geo.NewPoint(x, y)
		g.AddNewNodeToContainer(nil, n)
		return n
	}

	s1 := addNode(1, 0, 0, 40, 40)
	t1 := addNode(2, 0, 200, 40, 40)
	s2 := addNode(3, 200, 100, 40, 40)
	t2 := addNode(4, 200, 300, 40, 40)
	// Blockers pinning e1's vertical segment (Y=20..220) to X <= 100 and e2's (Y=120..320) to X >= 100.
	addNode(5, 100, 10, 40, 70) // blocks e1 to the right (ceil = 100)
	addNode(6, 60, 240, 40, 70) // blocks e2 to the left (floor = 100)

	e1 := g.Connect(s1, t1)
	e1.ID = 10
	e1.Points = []*geo.Point{
		geo.NewPoint(40, 20),
		geo.NewPoint(100, 20),
		geo.NewPoint(100, 220),
		geo.NewPoint(40, 220),
	}
	e2 := g.Connect(s2, t2)
	e2.ID = 11
	e2.Points = []*geo.Point{
		geo.NewPoint(200, 120),
		geo.NewPoint(100, 120),
		geo.NewPoint(100, 320),
		geo.NewPoint(200, 320),
	}

	if err := BalanceEdgeSegments(context.Background(), g); err != nil {
		t.Fatalf("BalanceEdgeSegments failed (possible infinite loop / budget exhaustion): %v", err)
	}
}

func TestOVGEdgeRouterRouteLineFallbackAvoidsNilOVGNodeAndSeesRoutedEdges(t *testing.T) {
	g := layoutgraph.NewGraph()
	a := layoutgraph.NewNode(1, 100, 60)
	a.TopLeft = geo.NewPoint(0, 0)
	b := layoutgraph.NewNode(2, 100, 60)
	b.TopLeft = geo.NewPoint(0, 160)
	g.AddNewNodeToContainer(nil, a)
	g.AddNewNodeToContainer(nil, b)

	e1 := g.Connect(a, b)
	e1.ID = 10
	e1.TargetArrowhead = layoutgraph.TriangleArrowhead
	e2 := g.Connect(a, b)
	e2.ID = 11
	e2.TargetArrowhead = layoutgraph.TriangleArrowhead

	// Construct a minimal OVG whose OccupiedPoints intentionally omits snap
	// ports (simulating dynamic face ports not indexed in OccupiedPoints).
	ovg := NewOVG(g.Nodes)
	aCenter := NewOVGNode(a.Center())
	bCenter := NewOVGNode(b.Center())
	ovg.Centers[a] = aCenter
	ovg.Centers[b] = bCenter

	// Record e1 as already routed in router.routes on the center port (50,60)->(50,160),
	// leaving e1.Points nil (matching in-flight generateRoutes state).
	r1 := &Route{
		GEdge: e1,
		OVGNodes: []*OVGNode{
			aCenter,
			NewOVGNode(geo.NewPoint(50, 60)),
			NewOVGNode(geo.NewPoint(50, 160)),
			bCenter,
		},
	}

	var flavor RouteGenerationFlavor
	guard, err := newRouteSearchWorkGuard(t.Context(), flavor, 100000)
	if err != nil {
		t.Fatal(err)
	}
	router := &ovgEdgeRouter{
		ovg:    ovg,
		graph:  g,
		routes: []*Route{r1},
		work:   guard,
	}

	nodes, _, blind, err := router.routeLine(t.Context(), e2)
	if err != nil {
		t.Fatalf("routeLine returned unexpected error: %v", err)
	}
	if blind {
		t.Fatalf("expected non-blind straight-line route between non-overlapping nodes")
	}
	if len(nodes) != 4 {
		t.Fatalf("expected 4 OVG nodes, got %d", len(nodes))
	}
	for i, n := range nodes {
		if n == nil || n.Point == nil {
			t.Fatalf("routeLine returned nil OVGNode at index %d (would panic on materialization)", i)
		}
	}
	// Because e1 already occupies center port (50, 60) -> (50, 160), duplicate
	// edge e2 must choose a distinct port rather than stacking on X=50.
	if nodes[1].X == 50 && nodes[2].X == 50 {
		t.Fatalf("routeLine ignored router.routes and stacked duplicate edge e2 onto occupied center port X=50")
	}
}

func TestOVGStraightLinesReuseEarlierRoutes(t *testing.T) {
	a, b := layoutgraph.NewNode(1, 100, 60), layoutgraph.NewNode(2, 100, 60)
	route := func(x float64) *Route {
		return &Route{
			GEdge: layoutgraph.NewEdge(a, b),
			OVGNodes: []*OVGNode{
				NewOVGNode(geo.NewPoint(50, 30)),
				NewOVGNode(geo.NewPoint(x, 60)),
				NewOVGNode(geo.NewPoint(x, 160)),
				NewOVGNode(geo.NewPoint(50, 190)),
			},
		}
	}
	var flavor RouteGenerationFlavor
	work, err := newRouteSearchWorkGuard(t.Context(), flavor, 1000)
	if err != nil {
		t.Fatal(err)
	}
	router := &ovgEdgeRouter{routes: []*Route{route(50)}, work: work}
	first, err := router.materializedRoutedEdges()
	if err != nil || len(first) != 1 {
		t.Fatalf("first search got %d routes, %v", len(first), err)
	}
	router.routes = append(router.routes, route(20))
	next, err := router.materializedRoutedEdges()
	if err != nil || len(next) != 2 {
		t.Fatalf("second search got %d routes, %v", len(next), err)
	}
	if next[0] != first[0] {
		t.Error("rebuilt an earlier route for the next straight line")
	}
	for i, x := range []float64{50, 20} {
		if p := next[i].Points; len(p) != 2 || p[0].X != x || p[1].X != x {
			t.Errorf("route %d missed port at %g", i, x)
		}
		if len(router.routes[i].GEdge.Points) != 0 {
			t.Errorf("route %d written to the graph before selecting a winner", i)
		}
	}
}
