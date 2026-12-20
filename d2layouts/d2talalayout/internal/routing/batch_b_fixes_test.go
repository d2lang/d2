package routing

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestNewOVGForHierarchyTransformsExternalObstaclesAndAvoidsLoopOffsetMirrorShift(t *testing.T) {
	// Horizontal direction: left hierarchy {a, b} where a has asymmetric
	// LoopOffsets[geo.Left] = 40, plus an external obstacle node obs NOT in h
	// positioned in the corridor between a and b.
	// TALA-04: mirroring must not shift a by LoopOffsets (which mismatched -X OVG ports).
	// TALA-03: mirroring and transposing must also transform external obstacle obs.
	g := layoutgraph.NewGraph()
	g.Directions[nil] = geo.Left

	a := layoutgraph.NewNode(1, 80, 60)
	a.TopLeft = geo.NewPoint(300, 0)
	a.LoopOffsets = map[geo.Orientation]float64{geo.Left: 40}
	a2 := layoutgraph.NewNode(4, 80, 60)
	a2.TopLeft = geo.NewPoint(300, 160)
	b := layoutgraph.NewNode(2, 80, 60)
	b.TopLeft = geo.NewPoint(0, 0)
	b2 := layoutgraph.NewNode(5, 80, 60)
	b2.TopLeft = geo.NewPoint(0, 160)
	// External obstacle in the open interior corridor (Y=70..150, X=120..220)
	// between the two rows so addIntersections tests grid points against obs.
	obs := layoutgraph.NewNode(3, 100, 80)
	obs.TopLeft = geo.NewPoint(120, 70)

	g.AddNewNodeToContainer(nil, a)
	g.AddNewNodeToContainer(nil, a2)
	g.AddNewNodeToContainer(nil, b)
	g.AddNewNodeToContainer(nil, b2)
	g.AddNewNodeToContainer(nil, obs)
	e := g.Connect(a, b)
	e.ID = 10
	e.TargetArrowhead = layoutgraph.TriangleArrowhead
	e2 := g.Connect(a2, b2)
	e2.ID = 11
	e2.TargetArrowhead = layoutgraph.TriangleArrowhead

	h := layoutgraph.NewHierarchy()
	h.Levels()[a] = 0
	h.Levels()[a2] = 0
	h.Levels()[b] = 1
	h.Levels()[b2] = 1
	a.Hierarchy = h
	a2.Hierarchy = h
	b.Hierarchy = h
	b2.Hierarchy = h

	origA := *a.TopLeft
	origB := *b.TopLeft
	origObs := *obs.TopLeft

	guard, err := newOVGBuildGuard(t.Context(), defaultOVGBuildLimits())
	if err != nil {
		t.Fatal(err)
	}
	ovg, err := newOVGForHierarchy(g, h, guard)
	if err != nil {
		t.Fatalf("newOVGForHierarchy failed: %v", err)
	}

	// Verify exact restoration of all transformed nodes.
	if *a.TopLeft != origA || *b.TopLeft != origB || *obs.TopLeft != origObs {
		t.Fatalf("node coordinates not restored: a=%v b=%v obs=%v", a.TopLeft, b.TopLeft, obs.TopLeft)
	}

	// Verify no non-port OVG grid node sits strictly inside a, b, or external obs.
	for _, n := range ovg.Nodes {
		if n.isPort() {
			continue
		}
		for _, boxNode := range []*layoutgraph.Node{a, b, obs} {
			if pointStrictlyInsideSwapBox(boxNode.Box, n.Point) {
				t.Fatalf("OVG grid node %v placed strictly inside node %d box (%v %vx%v)",
					n.Point, boxNode.ID, boxNode.TopLeft, boxNode.Width, boxNode.Height)
			}
		}
	}
}

func TestRefineEdgeSToLRejectsTargetInteriorPiercing(t *testing.T) {
	// 5-point route [P0, P1, P2, P3, P4] where P0..P3 is S-shaped and collapsing
	// to [P0, p, P4] makes p -> P4 cut straight through e.To's interior.
	g := layoutgraph.NewGraph()
	from := layoutgraph.NewNode(1, 60, 60)
	from.TopLeft = geo.NewPoint(0, 0)
	to := layoutgraph.NewNode(2, 100, 100)
	to.TopLeft = geo.NewPoint(120, 100)
	g.AddNewNodeToContainer(nil, from)
	g.AddNewNodeToContainer(nil, to)

	e := g.Connect(from, to)
	e.ID = 10
	// P0=(30,60) -> P1=(30,90) -> P2=(260,90) -> P3=(260,150) -> P4=(220,150)
	// sToLShapedBendPoint(P0..P3) = (30, 150).
	// Segment p(30,150) -> P4(220,150) cuts straight through `to` [120..220] x [100..200]!
	e.Points = []*geo.Point{
		geo.NewPoint(30, 60),
		geo.NewPoint(30, 90),
		geo.NewPoint(260, 90),
		geo.NewPoint(260, 150),
		geo.NewPoint(220, 150),
	}

	guard, err := newRouteWorkGuard(t.Context(), "test-refine-stol", 100000)
	if err != nil {
		t.Fatal(err)
	}
	swapped, err := refineEdgeGuarded(g, e, guard)
	if err != nil {
		t.Fatal(err)
	}
	if swapped {
		t.Fatalf("refineEdgeGuarded collapsed S-to-L through target node interior: %v", e.Points)
	}
}

func TestSwapEdgesOnAdjacentSidesBottomLeftOffsetsOutward(t *testing.T) {
	// Node n at [100..200] x [100..200].
	// aEdge exits Bottom face at (150, 200) -> (150, 240) -> (0, 240) -> (0, 300).
	// bEdge exits Left face at (100, 150) -> (60, 150) -> (60, 340) -> (20, 340).
	// Their 2nd segments cross at (60, 240) in the Bottom-Left quadrant.
	// Swapping must shift corners outward (-X and +Y), away from n and without re-crossing.
	g := layoutgraph.NewGraph()
	n := layoutgraph.NewNode(1, 100, 100)
	n.TopLeft = geo.NewPoint(100, 100)
	ta := layoutgraph.NewNode(2, 40, 40)
	ta.TopLeft = geo.NewPoint(-20, 300)
	tb := layoutgraph.NewNode(3, 40, 40)
	tb.TopLeft = geo.NewPoint(-20, 360)
	g.AddNewNodeToContainer(nil, n)
	g.AddNewNodeToContainer(nil, ta)
	g.AddNewNodeToContainer(nil, tb)

	aEdge := g.Connect(n, ta)
	aEdge.ID = 10
	aEdge.Points = []*geo.Point{
		geo.NewPoint(150, 200),
		geo.NewPoint(150, 240),
		geo.NewPoint(0, 240),
		geo.NewPoint(0, 300),
	}
	bEdge := g.Connect(n, tb)
	bEdge.ID = 11
	bEdge.Points = []*geo.Point{
		geo.NewPoint(100, 150),
		geo.NewPoint(60, 150),
		geo.NewPoint(60, 340),
		geo.NewPoint(0, 340),
		geo.NewPoint(0, 360),
	}

	orientationToEdges := map[geo.Orientation][]*layoutgraph.Edge{
		geo.Bottom: {aEdge},
		geo.Left:   {bEdge},
	}
	portToEdges := map[geo.Point][]*layoutgraph.Edge{
		*aEdge.Points[0]: {aEdge},
		*bEdge.Points[0]: {bEdge},
	}
	guard, err := newRouteWorkGuard(t.Context(), "test-adj-swap", 100000)
	if err != nil {
		t.Fatal(err)
	}
	swapped, err := swapEdgesOnAdjacentSides(n, orientationToEdges, portToEdges, guard)
	if err != nil {
		t.Fatal(err)
	}
	if !swapped {
		t.Fatalf("expected adjacent-side swap on Bottom+Left to succeed")
	}
	// Verify neither edge enters n's box and their legs do not cross each other.
	for _, e := range []*layoutgraph.Edge{aEdge, bEdge} {
		for i := 1; i < len(e.Points); i++ {
			if segmentEntersSwapBox(n.Box, e.Points[i-1], e.Points[i]) {
				t.Fatalf("edge %d segment %v->%v pierced host node n", e.ID, e.Points[i-1], e.Points[i])
			}
		}
	}
	for i := 1; i < len(aEdge.Points); i++ {
		s1 := geo.Segment{Start: aEdge.Points[i-1], End: aEdge.Points[i]}
		for j := 1; j < len(bEdge.Points); j++ {
			s2 := geo.Segment{Start: bEdge.Points[j-1], End: bEdge.Points[j]}
			if s1.Intersects(s2) {
				t.Fatalf("swapped Bottom+Left edges still cross at %v vs %v", s1, s2)
			}
		}
	}
}

func TestHasOpposingSegmentContinuesPastEndpointOnlyTouch(t *testing.T) {
	// Route has two collinear segments on y=0: [0 -> 50], detour down/up, then [100 -> 150].
	// Query segment [150 -> 50] only touches [0 -> 50] at endpoint 50, but directly opposes [100 -> 150].
	route := &Route{
		GEdge: &layoutgraph.Edge{TargetArrowhead: layoutgraph.TriangleArrowhead},
		OVGNodes: []*OVGNode{
			NewOVGNode(geo.NewPoint(0, 0)),
			NewOVGNode(geo.NewPoint(50, 0)),
			NewOVGNode(geo.NewPoint(50, 40)),
			NewOVGNode(geo.NewPoint(100, 40)),
			NewOVGNode(geo.NewPoint(100, 0)),
			NewOVGNode(geo.NewPoint(150, 0)),
			NewOVGNode(geo.NewPoint(150, 40)),
		},
	}
	guard, err := newRouteSearchWorkGuard(t.Context(), Default, MaxSearchWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	router := &ovgEdgeRouter{work: guard, routeDirections: make(map[*Route]routeDirectionIndex)}
	got, err := router.hasOpposingSegment(route, NewOVGNode(geo.NewPoint(150, 0)), NewOVGNode(geo.NewPoint(50, 0)))
	if err != nil {
		t.Fatal(err)
	}
	if !got {
		t.Fatalf("hasOpposingSegment aborted early on endpoint touch [0,50] and missed opposing segment [100,150]")
	}
}

func TestCanSwapEdgesOppositeSameSideCheckAndAntisymmetricBucketSort(t *testing.T) {
	g := layoutgraph.NewGraph()
	a := layoutgraph.NewNode(1, 100, 60)
	a.TopLeft = geo.NewPoint(0, 0)
	b := layoutgraph.NewNode(2, 100, 60)
	b.TopLeft = geo.NewPoint(200, 0)
	g.AddNewNodeToContainer(nil, a)
	g.AddNewNodeToContainer(nil, b)

	// 1. Opposite edges on different faces of b (left face X=200 vs top face X=250) must NOT swap.
	e1 := g.Connect(a, b)
	e1.ID = 10
	e2 := g.Connect(b, a)
	e2.ID = 11
	r1 := &Route{GEdge: e1, FromPort: *geo.NewPoint(100, 30), ToPort: *geo.NewPoint(200, 30)}
	r2 := &Route{GEdge: e2, FromPort: *geo.NewPoint(250, 0), ToPort: *geo.NewPoint(100, 20)}
	canSwap, err := r1.canSwapEdgesGuarded(r2, []*Route{r1, r2}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if canSwap {
		t.Fatalf("canSwapEdgesGuarded allowed swapping opposite edges attached to different faces of b")
	}

	// 2. Opposite edges on same facing sides with crossing port order:
	// reorderSelectedRoutes must be deterministic regardless of initial bucket order.
	makeSameSideRoutes := func() (*layoutgraph.Graph, *Route, *Route) {
		g2 := layoutgraph.NewGraph()
		na := layoutgraph.NewNode(1, 100, 60)
		na.TopLeft = geo.NewPoint(0, 0)
		nb := layoutgraph.NewNode(2, 100, 60)
		nb.TopLeft = geo.NewPoint(0, 160)
		g2.AddNewNodeToContainer(nil, na)
		g2.AddNewNodeToContainer(nil, nb)
		ea := g2.Connect(na, nb)
		ea.ID = 1
		eb := g2.Connect(nb, na)
		eb.ID = 2
		ra := &Route{
			GEdge:    ea,
			FromPort: *geo.NewPoint(10, 60),
			ToPort:   *geo.NewPoint(50, 160),
			OVGNodes: []*OVGNode{NewOVGNode(na.Center()), NewOVGNode(geo.NewPoint(10, 60)), NewOVGNode(geo.NewPoint(50, 160)), NewOVGNode(nb.Center())},
		}
		rb := &Route{
			GEdge:    eb,
			FromPort: *geo.NewPoint(30, 160),
			ToPort:   *geo.NewPoint(40, 60),
			OVGNodes: []*OVGNode{NewOVGNode(nb.Center()), NewOVGNode(geo.NewPoint(30, 160)), NewOVGNode(geo.NewPoint(40, 60)), NewOVGNode(na.Center())},
		}
		return g2, ra, rb
	}
	gA, ra1, rb1 := makeSameSideRoutes()
	guard1, err := newRouteSearchWorkGuard(t.Context(), Default, MaxSearchWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	if err := reorderSelectedRoutes(gA, []*Route{ra1, rb1}, guard1); err != nil {
		t.Fatal(err)
	}
	if ra1.GEdge.ID != 1 || rb1.GEdge.ID != 2 {
		t.Fatalf("expected canonical anchor sort to assign edge 1 to X=10 and edge 2 to X=40, got (%d, %d)", ra1.GEdge.ID, rb1.GEdge.ID)
	}
}

func TestRouteSelfIntersectsDetectsShaftCrossing(t *testing.T) {
	// 5-point self-crossing polyline where segment 0 (0,0)->(0,100) crosses segment 3 (50,50)->(-50,50).
	crossing := []*geo.Point{
		geo.NewPoint(0, 0),
		geo.NewPoint(0, 100),
		geo.NewPoint(50, 100),
		geo.NewPoint(50, 50),
		geo.NewPoint(-50, 50),
	}
	if !routeSelfIntersects(crossing) {
		t.Fatalf("routeSelfIntersects missed non-adjacent shaft crossing")
	}
	clean := []*geo.Point{
		geo.NewPoint(0, 0),
		geo.NewPoint(0, 100),
		geo.NewPoint(50, 100),
		geo.NewPoint(50, 160),
	}
	if routeSelfIntersects(clean) {
		t.Fatalf("routeSelfIntersects false-positived on clean non-crossing route")
	}
}

func TestOVGMergePortsPreservesDirectedUniformFaces(t *testing.T) {
	n := layoutgraph.NewNode(1, 80, 50)
	n.TopLeft = geo.NewPoint(0, 0)
	dst := NewOVG(nil)
	src := NewOVG([]*layoutgraph.Node{n})
	src.directedUniformFaces = map[*layoutgraph.Node]portDirectionSet{
		n: newPortDirectionSet(geo.Bottom),
	}

	guard, err := newOVGBuildGuard(context.Background(), defaultOVGBuildLimits())
	if err != nil {
		t.Fatal(err)
	}
	if err := dst.mergePorts(src, guard); err != nil {
		t.Fatal(err)
	}
	if !dst.directedUniformFaces[n].has(geo.Bottom) {
		t.Fatalf("mergePorts dropped directedUniformFaces[n] (got %v)", dst.directedUniformFaces[n])
	}
}
