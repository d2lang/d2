package routing

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestSearchUnrelatedContainerFallbackAvoidsBlindDiagonal(t *testing.T) {
	t.Parallel()

	// Layout:
	// - fillerLeft and fillerRight sit flush against col1 on left/right so src
	//   cannot escape sideways out of col1.
	// - blockerBelow sits flush below src inside col1.
	// - upperBox is a sibling container above src inside col1 containing two
	//   non-overlapping leaves on its left half and open whitespace on its right.
	// - dst sits to the right of fillerRight.
	// Phase 1 (strict) rejects stepping into upperBox; Phase 2 must route
	// orthogonally through upperBox's whitespace (avoiding leaves and
	// fillerRight) instead of falling back to a blind center-to-center diagonal.
	g := layoutgraph.NewGraph()

	fillerLeft := layoutgraph.NewNode(1, 80, 440)
	fillerLeft.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(nil, fillerLeft)

	col1 := layoutgraph.NewNode(2, 220, 440)
	col1.TopLeft = geo.NewPoint(80, 0)
	col1.SetContainer(true)
	g.AddNewNodeToContainer(nil, col1)

	upperBox := layoutgraph.NewNode(3, 200, 160)
	upperBox.TopLeft = geo.NewPoint(90, 20)
	upperBox.SetContainer(true)
	g.AddNewNodeToContainer(col1, upperBox)

	innerTarget := layoutgraph.NewNode(9, 40, 40)
	innerTarget.TopLeft = geo.NewPoint(100, 30)
	g.AddNewNodeToContainer(upperBox, innerTarget)

	upperLeaf := layoutgraph.NewNode(4, 60, 60)
	upperLeaf.TopLeft = geo.NewPoint(100, 100)
	g.AddNewNodeToContainer(upperBox, upperLeaf)

	src := layoutgraph.NewNode(5, 180, 60)
	src.TopLeft = geo.NewPoint(100, 210)
	g.AddNewNodeToContainer(col1, src)

	blockerBelow := layoutgraph.NewNode(6, 200, 140)
	blockerBelow.TopLeft = geo.NewPoint(90, 280)
	g.AddNewNodeToContainer(col1, blockerBelow)

	fillerRight := layoutgraph.NewNode(7, 140, 440)
	fillerRight.TopLeft = geo.NewPoint(300, 0)
	g.AddNewNodeToContainer(nil, fillerRight)

	dst := layoutgraph.NewNode(8, 100, 60)
	dst.TopLeft = geo.NewPoint(480, 210)
	g.AddNewNodeToContainer(nil, dst)

	innerEdge := g.Connect(upperLeaf, innerTarget)
	edge := g.Connect(src, dst)
	edges := []*layoutgraph.Edge{innerEdge, edge}

	ovg, err := buildOVGFromGraphWithLimits(context.Background(), g, nil, defaultOVGBuildLimits())
	if err != nil {
		t.Fatalf("buildOVG failed: %v", err)
	}

	// Strict mode (straightLineFallback=false) still rejects unrelated container traversal.
	strictRouter, err := newOVGEdgeRouter(context.Background(), Default, ovg, g, nil, edges)
	if err != nil {
		t.Fatalf("newOVGEdgeRouter failed: %v", err)
	}
	if strictResp := strictRouter.generateRoutes(context.Background(), false); strictResp.Err == nil {
		t.Fatalf("expected strict mode without fallback to fail on caged source, got route=%v", strictResp.Routes)
	}

	// Fallback mode (straightLineFallback=true) should take Phase 2 orthogonal
	// container-whitespace routing with 0 blind fallbacks and 0 leaf/filler hits.
	router, err := newOVGEdgeRouter(context.Background(), Default, ovg, g, nil, edges)
	if err != nil {
		t.Fatalf("newOVGEdgeRouter failed: %v", err)
	}
	resp := router.generateRoutes(context.Background(), true)
	if resp.Err != nil {
		t.Fatalf("generateRoutes with fallback failed: %v", resp.Err)
	}
	if resp.BlindFallbackCount != 0 {
		t.Fatalf("expected 0 blind fallbacks, got %d", resp.BlindFallbackCount)
	}
	var got *Route
	for _, r := range resp.Routes {
		if r.GEdge == edge {
			got = r
			break
		}
	}
	if got == nil {
		t.Fatal("missing route for src -> dst")
	}
	pts := got.createSegmentEndpoints()
	if len(pts) < 4 {
		t.Fatalf("expected orthogonal detour around fillerRight, got %v", pts)
	}
	for i := 0; i+1 < len(pts); i++ {
		a, b := pts[i], pts[i+1]
		if math.Abs(a.X-b.X) > 1e-3 && math.Abs(a.Y-b.Y) > 1e-3 {
			t.Fatalf("expected orthogonal route, found diagonal segment %v -> %v", a, b)
		}
		for _, blocker := range []*layoutgraph.Node{fillerLeft, fillerRight, blockerBelow, upperLeaf, innerTarget} {
			if blocker.PassesThrough(a, b) {
				t.Fatalf("route segment %v -> %v pierced obstacle node %d (%+v)", a, b, blocker.ID, blocker.Box)
			}
		}
	}
}

func TestFlavorSelectionPrefersZeroBlindFallbacks(t *testing.T) {
	t.Parallel()

	// A flavor with 0 blind fallbacks must beat a flavor with a shorter raw
	// Euclidean distance caused by a blind fallback.
	blindShorter := GenerateRouteResponse{Flavor: Default, Distance: 150, BlindFallbackCount: 1}
	cleanLonger := GenerateRouteResponse{Flavor: ShortestToLongest, Distance: 800, BlindFallbackCount: 0}
	cleanShorter := GenerateRouteResponse{Flavor: LongestToShortest, Distance: 750, BlindFallbackCount: 0}

	bestBlind := math.MaxInt
	leastDist := math.Inf(1)
	var chosen RouteGenerationFlavor

	for _, resp := range []GenerateRouteResponse{blindShorter, cleanLonger, cleanShorter} {
		if isBetterRouteFlavorResponse(resp, bestBlind, leastDist) {
			bestBlind = resp.BlindFallbackCount
			leastDist = resp.Distance
			chosen = resp.Flavor
		}
	}
	if chosen != LongestToShortest || bestBlind != 0 || leastDist != 750 {
		t.Fatalf("chosen=(%v, blind=%d, dist=%.1f), want (LongestToShortest, 0, 750)", chosen, bestBlind, leastDist)
	}
	if isBetterRouteFlavorResponse(blindShorter, bestBlind, leastDist) {
		t.Fatal("higher BlindFallbackCount must never beat lower BlindFallbackCount")
	}
}

func TestAddCorridorLanePointsStarvedInterContainerCorridor(t *testing.T) {
	t.Parallel()

	t.Run("horizontal corridor for disjoint overlapping edges", func(t *testing.T) {
		t.Parallel()
		g := layoutgraph.NewGraph()

		topC := layoutgraph.NewNode(1, 460, 120)
		topC.TopLeft = geo.NewPoint(0, 0)
		topC.SetContainer(true)
		g.AddNewNodeToContainer(nil, topC)

		botC := layoutgraph.NewNode(2, 460, 120)
		botC.TopLeft = geo.NewPoint(0, 200) // 80px vertical corridor y=(120, 200)
		botC.SetContainer(true)
		g.AddNewNodeToContainer(nil, botC)

		a1 := layoutgraph.NewNode(3, 80, 50)
		a1.TopLeft = geo.NewPoint(200, 40)
		g.AddNewNodeToContainer(topC, a1)

		a2 := layoutgraph.NewNode(4, 80, 50)
		a2.TopLeft = geo.NewPoint(340, 40)
		g.AddNewNodeToContainer(topC, a2)

		b1 := layoutgraph.NewNode(5, 80, 50)
		b1.TopLeft = geo.NewPoint(40, 240)
		g.AddNewNodeToContainer(botC, b1)

		b2 := layoutgraph.NewNode(6, 80, 50)
		b2.TopLeft = geo.NewPoint(220, 240)
		g.AddNewNodeToContainer(botC, b2)

		e1 := g.Connect(a1, b1) // X span [40, 280]
		e2 := g.Connect(a2, b2) // X span [220, 420] -> overlaps [220, 280]

		ovg, err := buildOVGFromGraphWithLimits(context.Background(), g, nil, defaultOVGBuildLimits())
		if err != nil {
			t.Fatalf("buildOVG failed: %v", err)
		}
		guard, err := newOVGBuildGuard(context.Background(), defaultOVGBuildLimits())
		if err != nil {
			t.Fatal(err)
		}
		hasMultiple, err := ovg.hasMultipleCorridorTracks(true, 120, 200, 40, 420, guard)
		if err != nil {
			t.Fatal(err)
		}
		if !hasMultiple {
			t.Fatal("expected >= 2 well-separated horizontal tracks in (120, 200)")
		}

		if err := RouteEdges(context.Background(), g, []*layoutgraph.Edge{e1, e2}); err != nil {
			t.Fatalf("RouteEdges failed: %v", err)
		}
		for _, e := range []*layoutgraph.Edge{e1, e2} {
			for i := 0; i+1 < len(e.Points); i++ {
				a, b := e.Points[i], e.Points[i+1]
				if math.Abs(a.X-b.X) > 1e-3 && math.Abs(a.Y-b.Y) > 1e-3 {
					t.Fatalf("edge %d fell back to diagonal segment %v -> %v", e.ID, a, b)
				}
			}
		}
		for i := 0; i+1 < len(e1.Points); i++ {
			for j := 0; j+1 < len(e2.Points); j++ {
				if isNonSharedCrossing(e1, e2, i, j) {
					t.Fatalf("parallel corridor edges unexpectedly crossed: e1=%v e2=%v", e1.Points, e2.Points)
				}
			}
		}
	})

	t.Run("vertical corridor for disjoint overlapping edges", func(t *testing.T) {
		t.Parallel()
		g := layoutgraph.NewGraph()

		leftC := layoutgraph.NewNode(1, 120, 460)
		leftC.TopLeft = geo.NewPoint(0, 0)
		leftC.SetContainer(true)
		g.AddNewNodeToContainer(nil, leftC)

		rightC := layoutgraph.NewNode(2, 120, 460)
		rightC.TopLeft = geo.NewPoint(200, 0) // 80px horizontal corridor x=(120, 200)
		rightC.SetContainer(true)
		g.AddNewNodeToContainer(nil, rightC)

		a1 := layoutgraph.NewNode(3, 50, 80)
		a1.TopLeft = geo.NewPoint(40, 200)
		g.AddNewNodeToContainer(leftC, a1)

		a2 := layoutgraph.NewNode(4, 50, 80)
		a2.TopLeft = geo.NewPoint(40, 340)
		g.AddNewNodeToContainer(leftC, a2)

		b1 := layoutgraph.NewNode(5, 50, 80)
		b1.TopLeft = geo.NewPoint(240, 40)
		g.AddNewNodeToContainer(rightC, b1)

		b2 := layoutgraph.NewNode(6, 50, 80)
		b2.TopLeft = geo.NewPoint(240, 220)
		g.AddNewNodeToContainer(rightC, b2)

		e1 := g.Connect(a1, b1)
		e2 := g.Connect(a2, b2)

		ovg, err := buildOVGFromGraphWithLimits(context.Background(), g, nil, defaultOVGBuildLimits())
		if err != nil {
			t.Fatalf("buildOVG failed: %v", err)
		}
		guard, err := newOVGBuildGuard(context.Background(), defaultOVGBuildLimits())
		if err != nil {
			t.Fatal(err)
		}
		hasMultiple, err := ovg.hasMultipleCorridorTracks(false, 120, 200, 40, 420, guard)
		if err != nil {
			t.Fatal(err)
		}
		if !hasMultiple {
			t.Fatal("expected >= 2 well-separated vertical tracks in (120, 200)")
		}
		if err := RouteEdges(context.Background(), g, []*layoutgraph.Edge{e1, e2}); err != nil {
			t.Fatalf("RouteEdges failed: %v", err)
		}
		for _, e := range []*layoutgraph.Edge{e1, e2} {
			for i := 0; i+1 < len(e.Points); i++ {
				a, b := e.Points[i], e.Points[i+1]
				if math.Abs(a.X-b.X) > 1e-3 && math.Abs(a.Y-b.Y) > 1e-3 {
					t.Fatalf("edge %d fell back to diagonal segment %v -> %v", e.ID, a, b)
				}
			}
		}
	})

	t.Run("shared-endpoint fan-in has zero disjoint demand", func(t *testing.T) {
		t.Parallel()
		a := layoutgraph.NewNode(1, 50, 50)
		b := layoutgraph.NewNode(2, 50, 50)
		target := layoutgraph.NewNode(3, 50, 50)
		guard, err := newOVGBuildGuard(context.Background(), defaultOVGBuildLimits())
		if err != nil {
			t.Fatal(err)
		}
		demand, err := corridorDisjointOverlapDemand([]corridorEdgeSpan{
			{from: a, to: target, minSpan: 0, maxSpan: 200},
			{from: b, to: target, minSpan: 100, maxSpan: 300},
		}, 4, guard)
		if err != nil {
			t.Fatal(err)
		}
		if demand != 0 {
			t.Fatalf("shared-endpoint fan-in demand = %d, want 0", demand)
		}
	})

	t.Run("respects OVG work limit and cancellation", func(t *testing.T) {
		t.Parallel()
		a := layoutgraph.NewNode(1, 50, 50)
		b := layoutgraph.NewNode(2, 50, 50)
		c := layoutgraph.NewNode(3, 50, 50)
		d := layoutgraph.NewNode(4, 50, 50)
		spans := []corridorEdgeSpan{
			{from: a, to: b, minSpan: 0, maxSpan: 200},
			{from: c, to: d, minSpan: 50, maxSpan: 250},
		}

		tight := defaultOVGBuildLimits()
		tight.work = 1
		guard, err := newOVGBuildGuard(context.Background(), tight)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := corridorDisjointOverlapDemand(spans, 4, guard); err == nil {
			t.Fatal("expected OVG work-limit error under 1-unit budget")
		}

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := newOVGBuildGuard(ctx, defaultOVGBuildLimits()); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled guard error = %v, want context.Canceled", err)
		}
	})
}

func TestBalanceRegularEdgesAvoidsNewDiagonalCrossings(t *testing.T) {
	t.Parallel()

	buildGraph := func(includeDiag bool) (*layoutgraph.Graph, *layoutgraph.Edge, *layoutgraph.Edge) {
		g := layoutgraph.NewGraph()
		n1 := layoutgraph.NewNode(1, 60, 40)
		n1.TopLeft = geo.NewPoint(200, 0)
		n2 := layoutgraph.NewNode(2, 60, 40)
		n2.TopLeft = geo.NewPoint(0, 200)
		n3 := layoutgraph.NewNode(3, 60, 40)
		n3.TopLeft = geo.NewPoint(300, 0)
		n4 := layoutgraph.NewNode(4, 60, 40)
		n4.TopLeft = geo.NewPoint(100, 200)
		for _, n := range []*layoutgraph.Node{n1, n2, n3, n4} {
			g.AddNewNodeToContainer(nil, n)
		}

		// Regular Z-route runs right-to-left at y=50 (strictly left of diag,
		// which passes through x=289.4 at y=50). Unconstrained balancing slides
		// y=50 down to y=120 where diag is at x=215, causing 2 new crossings.
		regular := g.Connect(n1, n2)
		regular.Points = []*geo.Point{
			geo.NewPoint(230, 40),
			geo.NewPoint(230, 50),
			geo.NewPoint(30, 50),
			geo.NewPoint(30, 200),
		}

		var diag *layoutgraph.Edge
		if includeDiag {
			diag = g.Connect(n3, n4)
			diag.Points = []*geo.Point{
				geo.NewPoint(300, 40),
				geo.NewPoint(130, 200),
			}
		}
		return g, regular, diag
	}

	// Non-vacuous control: without diag, balancing slides the horizontal segment
	// from y=50 into [80, 200] (around y=120).
	gCtrl, regCtrl, _ := buildGraph(false)
	ctrlGuard, err := newRouteWorkGuard(context.Background(), "diagonal balance control", maxRouteStageWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	if err := balanceRegularEdgesGuarded(gCtrl, nil, []*layoutgraph.Edge{regCtrl}, nil, ctrlGuard); err != nil {
		t.Fatalf("control balanceRegularEdgesGuarded failed: %v", err)
	}
	if regCtrl.Points[1].Y <= 80 {
		t.Fatalf("control balancing did not slide y=50 into diagonal band [80, 200]: got y=%.1f", regCtrl.Points[1].Y)
	}

	// With diag present, balancing must keep y=50 and introduce 0 crossings.
	g, regular, diag := buildGraph(true)
	countCrossings := func() int {
		n := 0
		for i := 0; i+1 < len(regular.Points); i++ {
			for j := 0; j+1 < len(diag.Points); j++ {
				if isNonSharedCrossing(regular, diag, i, j) {
					n++
				}
			}
		}
		return n
	}
	if before := countCrossings(); before != 0 {
		t.Fatalf("expected 0 initial crossings before balancing, got %d", before)
	}
	guard, err := newRouteWorkGuard(context.Background(), "diagonal balance", maxRouteStageWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	if err := balanceRegularEdgesGuarded(g, []*layoutgraph.Edge{diag}, []*layoutgraph.Edge{regular}, nil, guard); err != nil {
		t.Fatalf("balanceRegularEdgesGuarded failed: %v", err)
	}
	if after := countCrossings(); after != 0 {
		t.Fatalf("balancing introduced %d crossings against diagonal edge (regular=%v)", after, regular.Points)
	}
	if math.Abs(regular.Points[1].Y-50) > 1e-6 {
		t.Fatalf("expected regular horizontal segment to stay at y=50 to avoid diagonal, got y=%.1f", regular.Points[1].Y)
	}

	// Work-limit test for balanceWorsensDiagonalCrossings.
	tightGuard, err := newRouteWorkGuard(context.Background(), "diagonal balance tight", 1)
	if err != nil {
		t.Fatal(err)
	}
	seg := layoutgraph.NewEdgeSegment(regular.Points[1], regular.Points[2], regular)
	if _, err := balanceWorsensDiagonalCrossings(g, []*layoutgraph.EdgeSegment{seg}, []float64{120}, []*layoutgraph.Edge{diag}, false, tightGuard); !errors.Is(err, errRouteStageWorkLimit) {
		t.Fatalf("tight guard error = %v, want errRouteStageWorkLimit", err)
	}
}
