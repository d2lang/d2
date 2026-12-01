package routing

import (
	"math"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestBalanceEdgeSegmentsKeepsEndpointsAttached(t *testing.T) {
	g := layoutgraph.NewGraph()
	src := layoutgraph.NewNode(1, 100, 120)
	src.TopLeft = geo.NewPoint(0, 100)
	g.AddNewNodeToContainer(nil, src)

	mid := layoutgraph.NewNode(2, 80, 60)
	mid.TopLeft = geo.NewPoint(140, 200)
	g.AddNewNodeToContainer(nil, mid)

	dst := layoutgraph.NewNode(3, 80, 60)
	dst.TopLeft = geo.NewPoint(280, 50)
	g.AddNewNodeToContainer(nil, dst)

	// e1 leaves src's top face horizontally along Y=100 (coincident with src's
	// top wall), then turns up to dst. Grouping that first segment with an
	// interior segment at Y=100 must never pull e1.Points[0] off src's border.
	e1 := g.Connect(src, dst)
	e1.Points = []*geo.Point{
		geo.NewPoint(100, 100),
		geo.NewPoint(200, 100),
		geo.NewPoint(200, 80),
		geo.NewPoint(280, 80),
	}

	e2 := g.Connect(mid, dst)
	e2.Points = []*geo.Point{
		geo.NewPoint(180, 200),
		geo.NewPoint(180, 100),
		geo.NewPoint(240, 100),
		geo.NewPoint(240, 95),
		geo.NewPoint(280, 95),
	}

	if err := BalanceEdgeSegments(t.Context(), g); err != nil {
		t.Fatalf("BalanceEdgeSegments returned error: %v", err)
	}

	start := e1.Points[0]
	onBorder := (math.Abs(start.X-src.TopLeft.X) <= 1 || math.Abs(start.X-(src.TopLeft.X+src.Width)) <= 1) &&
		start.Y >= src.TopLeft.Y-1 && start.Y <= src.TopLeft.Y+src.Height+1 ||
		(math.Abs(start.Y-src.TopLeft.Y) <= 1 || math.Abs(start.Y-(src.TopLeft.Y+src.Height)) <= 1) &&
			start.X >= src.TopLeft.X-1 && start.X <= src.TopLeft.X+src.Width+1
	if !onBorder {
		t.Fatalf("BalanceEdgeSegments detached e1 start %v from src box (%.0f,%.0f %.0fx%.0f)",
			start, src.TopLeft.X, src.TopLeft.Y, src.Width, src.Height)
	}

	// Regression: a tangential horizontal segment starting at the midpoint of
	// src's top edge (50, 100) must not be pulled downward into src's interior
	// (e.g., Y=110), even though 110 lies within [src.Y, src.Y+src.Height].
	gIn := layoutgraph.NewGraph()
	srcIn := layoutgraph.NewNode(1, 100, 120)
	srcIn.TopLeft = geo.NewPoint(0, 100)
	gIn.AddNewNodeToContainer(nil, srcIn)
	dstIn := layoutgraph.NewNode(2, 80, 60)
	dstIn.TopLeft = geo.NewPoint(280, 80)
	gIn.AddNewNodeToContainer(nil, dstIn)
	eIn := gIn.Connect(srcIn, dstIn)
	eIn.Points = []*geo.Point{
		geo.NewPoint(50, 100),
		geo.NewPoint(200, 100),
		geo.NewPoint(200, 110),
		geo.NewPoint(280, 110),
	}
	seg := layoutgraph.NewEdgeSegment(eIn.Points[0], eIn.Points[1], eIn)
	if balanceKeepsEndpointsAttached([]*layoutgraph.EdgeSegment{seg}, []float64{110}, false) {
		t.Fatalf("balanceKeepsEndpointsAttached allowed tangential top-border port (50,100) to slide into node interior (50,110)")
	}
	if !balanceKeepsEndpointsAttached([]*layoutgraph.EdgeSegment{seg}, []float64{100}, false) {
		t.Fatalf("balanceKeepsEndpointsAttached rejected unchanged border port")
	}
}

func TestDirectedFacePortsDoesNotBleedIntoUndirectedScope(t *testing.T) {
	g := layoutgraph.NewGraph()
	g.Directions[nil] = geo.Bottom

	undir := layoutgraph.NewNode(1, 300, 200)
	undir.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(nil, undir)

	hub := layoutgraph.NewNode(2, 220, 60)
	hub.TopLeft = geo.NewPoint(20, 20)
	g.AddNewNodeToContainer(undir, hub)
	levels := map[*layoutgraph.Node]int{hub: 0}
	for i := 0; i < 4; i++ {
		child := layoutgraph.NewNode(layoutgraph.EntityID(10+i), 40, 40)
		child.TopLeft = geo.NewPoint(20+float64(i)*55, 130)
		g.AddNewNodeToContainer(undir, child)
		levels[child] = 1
		e := g.Connect(hub, child)
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
	}
	h := layoutgraph.NewHierarchy()
	h.LevelCount = 2
	h.ReplaceLevels(levels)
	for n := range levels {
		n.Hierarchy = h
	}

	if got := directedScopeFlowDir(hub); got != geo.NONE {
		t.Fatalf("directedScopeFlowDir(hub inside undirected container) = %v, want geo.NONE", got)
	}

	guard, err := newOVGBuildGuard(t.Context(), defaultOVGBuildLimits())
	if err != nil {
		t.Fatal(err)
	}
	guard.directedFacePorts = true
	ovg := NewOVG(g.Nodes)
	handled, err := ovg.addDirectedFacePorts(hub, guard)
	if err != nil {
		t.Fatalf("addDirectedFacePorts error: %v", err)
	}
	if handled {
		t.Fatalf("addDirectedFacePorts must not activate inside an undirected container")
	}
}

func TestSortEdgesWithFlowSymmetry(t *testing.T) {
	// Rank 0 (src) -> rank 1 (mid) and rank 0 (src) -> rank 2 (far).
	// Under geo.Top (upward flow), src sits at the bottom (largest Y) and far
	// sits at the top (smallest Y); flow-aware TopDownLeftRight must still route
	// the short rank-0->1 edge before the long rank-0->2 skip edge.
	g := layoutgraph.NewGraph()
	src := layoutgraph.NewNode(1, 80, 50)
	src.TopLeft = geo.NewPoint(100, 400)
	mid := layoutgraph.NewNode(2, 80, 50)
	mid.TopLeft = geo.NewPoint(100, 200)
	far := layoutgraph.NewNode(3, 80, 50)
	far.TopLeft = geo.NewPoint(100, 0)
	for _, n := range []*layoutgraph.Node{src, mid, far} {
		g.AddNewNodeToContainer(nil, n)
	}
	skip := g.Connect(src, far)
	short := g.Connect(src, mid)
	edges := []*layoutgraph.Edge{skip, short}

	sortEdgesWithFlow(TopDownLeftRight, edges, nil, geo.Top)
	if edges[0] != short || edges[1] != skip {
		t.Fatalf("upward flow-aware sort ordered skip before short: got [%v, %v]", edges[0].ID, edges[1].ID)
	}

	// Horizontal geo.Left mirror: src at largest X, far at smallest X.
	src.TopLeft = geo.NewPoint(400, 100)
	mid.TopLeft = geo.NewPoint(200, 100)
	far.TopLeft = geo.NewPoint(0, 100)
	edges = []*layoutgraph.Edge{skip, short}
	sortEdgesWithFlow(TopDownLeftRight, edges, nil, geo.Left)
	if edges[0] != short || edges[1] != skip {
		t.Fatalf("leftward flow-aware sort ordered skip before short: got [%v, %v]", edges[0].ID, edges[1].ID)
	}

	// Verify WithDirectedFlowOrder enables flow-aware ordering independently of
	// face ports / multi-flavor routing, and WithAvoidNodeLabels activates
	// considerNodeLabels on newSharingOVGEdgeRouter.
	if !useDirectedFlowOrder(WithDirectedFlowOrder(t.Context())) {
		t.Fatalf("WithDirectedFlowOrder did not set context flag")
	}
	g.Directions[nil] = geo.Top
	src.TopLeft = geo.NewPoint(100, 400)
	mid.TopLeft = geo.NewPoint(100, 200)
	far.TopLeft = geo.NewPoint(100, 0)
	routeCtx := WithDirectedFlowOrder(WithAvoidNodeLabels(t.Context()))
	ovgGuard, err := newOVGBuildGuard(routeCtx, defaultOVGBuildLimits())
	if err != nil {
		t.Fatal(err)
	}
	ovg, err := buildOVGFromGraphWithGuard(g, nil, ovgGuard)
	if err != nil {
		t.Fatal(err)
	}
	searchGuard, err := newRouteSearchWorkGuard(routeCtx, TopDownLeftRight, maxRouteSearchWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	router, err := newSharingOVGEdgeRouter(searchGuard, ovg, g, nil, []*layoutgraph.Edge{skip, short}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !router.considerNodeLabels {
		t.Fatalf("expected WithAvoidNodeLabels to initialize router.considerNodeLabels = true")
	}
	if len(router.edges) != 2 || router.edges[0] != short || router.edges[1] != skip {
		t.Fatalf("WithDirectedFlowOrder did not sort upward edges short-before-skip: got [%v, %v]", router.edges[0].ID, router.edges[1].ID)
	}
}

func TestAddDirectedFacePortsClampsHighFanToMaxDynamicFacePorts(t *testing.T) {
	g := layoutgraph.NewGraph()
	g.Directions[nil] = geo.Bottom

	hub := layoutgraph.NewNode(1, 675, 60)
	hub.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(nil, hub)
	levels := map[*layoutgraph.Node]int{hub: 0}
	for i := 0; i < 25; i++ {
		child := layoutgraph.NewNode(layoutgraph.EntityID(10+i), 40, 40)
		child.TopLeft = geo.NewPoint(float64(i)*60, 140)
		g.AddNewNodeToContainer(nil, child)
		levels[child] = 1
		e := g.Connect(hub, child)
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
	}
	h := layoutgraph.NewHierarchy()
	h.LevelCount = 2
	h.ReplaceLevels(levels)
	for n := range levels {
		n.Hierarchy = h
	}

	guard, err := newOVGBuildGuard(t.Context(), defaultOVGBuildLimits())
	if err != nil {
		t.Fatal(err)
	}
	guard.directedFacePorts = true
	ovg := NewOVG(g.Nodes)
	handled, err := ovg.addDirectedFacePorts(hub, guard)
	if err != nil {
		t.Fatalf("addDirectedFacePorts error: %v", err)
	}
	if !handled {
		t.Fatalf("expected addDirectedFacePorts to handle 25-way stretched hub (clamped to %d ports)", maxDynamicFacePorts)
	}
	bottomPorts := make(map[geo.Point]bool)
	for _, port := range ovg.Ports[hub] {
		if port.hasPortDirection(hub, geo.Bottom) {
			bottomPorts[*port.Point] = true
		}
	}
	if len(bottomPorts) != maxDynamicFacePorts {
		t.Fatalf("got %d distinct bottom ports on 25-way stretched hub, want %d", len(bottomPorts), maxDynamicFacePorts)
	}
}

func TestComputeDirectedNestedTurnMixedDepthSameRankCorridor(t *testing.T) {
	// Hub at Y=[0..66] fanning down to 8 same-rank peers: peers[0..6] at Y=267
	// (gap=201) and peers[7] taller at Y=202 (gap=136, 65px closer).
	// Left-side peers[0..3] must STILL get active, strictly monotonic nested turn
	// targets bounded inside the shared nearest-rank corridor [66..202].
	hub := layoutgraph.NewNode(1, 278, 66)
	hub.TopLeft = geo.NewPoint(1212, 0)
	h := layoutgraph.NewHierarchy()
	h.LevelCount = 3
	levels := map[*layoutgraph.Node]int{hub: 0}
	xs := []float64{0, 340, 680, 1020, 1360, 1700, 2040, 2380}
	peers := make([]directedEdgePeer, 8)
	pts := make([]geo.Point, 8)
	for i := 0; i < 8; i++ {
		w, ht, y := 320.0, 188.0, 267.0
		if i == 7 {
			w, ht, y = 187.0, 318.0, 202.0
		}
		p := layoutgraph.NewNode(layoutgraph.EntityID(10+i), w, ht)
		p.TopLeft = geo.NewPoint(xs[i], y)
		p.Hierarchy = h
		levels[p] = 1
		peers[i] = directedEdgePeer{peer: p, peerCross: p.Center().X, peerLevel: 1}
		pts[i] = geo.Point{X: 1234 + float64(i)*33, Y: 66}
	}
	hub.Hierarchy = h
	h.ReplaceLevels(levels)

	prevTarget := 66.0
	for i := 0; i < 4; i++ {
		nt := computeDirectedNestedTurn(hub, geo.Bottom, peers, pts, i)
		if !nt.active {
			t.Fatalf("left-side same-rank peer %d aborted nested turn due to opposite-side taller sibling", i)
		}
		if nt.target <= prevTarget || nt.target >= 202 {
			t.Fatalf("left-side peer %d nested turn target=%.1f out of monotonic corridor (%.1f, 202)", i, nt.target, prevTarget)
		}
		prevTarget = nt.target
	}

	// Truly skipping an intermediate rank (left-side peers at level 2 while
	// right-side peer 7 sits at level 1) must still disable nested turns.
	for i := 0; i < 4; i++ {
		peers[i].peerLevel = 2
	}
	if nt := computeDirectedNestedTurn(hub, geo.Bottom, peers, pts, 2); nt.active {
		t.Fatalf("expected nested turn to bail out when all branches on this side skip an intermediate rank, got %+v", nt)
	}
}
