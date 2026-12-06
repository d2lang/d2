package routing

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestEstimateRouteCostCountsNonSharedCrossingsWithFixedWidthAccumulator(t *testing.T) {
	first := &layoutgraph.Edge{Points: []*geo.Point{geo.NewPoint(0, 0), geo.NewPoint(10, 10)}}
	second := &layoutgraph.Edge{Points: []*geo.Point{geo.NewPoint(0, 10), geo.NewPoint(10, 0)}}

	var crossings int64 = countNonSharedCrossings(first, second)
	if crossings != 1 {
		t.Fatalf("crossing count = %d, want 1", crossings)
	}
	const crossingCost = 250.0
	want := first.Length() + crossingCost
	if got := estimateRouteCost(layoutgraph.Edges{first, second}, first, crossingCost); got != want {
		t.Fatalf("route cost = %v, want %v", got, want)
	}
}

func TestEstimateRouteCostGuardedMatchesAndChargesEveryScan(t *testing.T) {
	first := &layoutgraph.Edge{Points: []*geo.Point{geo.NewPoint(0, 0), geo.NewPoint(10, 10)}}
	second := &layoutgraph.Edge{Points: []*geo.Point{geo.NewPoint(0, 10), geo.NewPoint(10, 0)}}
	edges := layoutgraph.Edges{first, second}
	const crossingCost = 250.0

	guard, err := newRouteWorkGuard(context.Background(), "route cost", 4)
	if err != nil {
		t.Fatal(err)
	}
	got, err := estimateRouteCostGuarded(edges, first, crossingCost, guard)
	if err != nil {
		t.Fatal(err)
	}
	if want := estimateRouteCost(edges, first, crossingCost); got != want {
		t.Fatalf("guarded route cost = %v, want %v", got, want)
	}
	used := guard.used
	if used != 4 {
		t.Fatalf("guarded route cost charged %d units, want 4", used)
	}

	limited, err := newRouteWorkGuard(context.Background(), "route cost", used-1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := estimateRouteCostGuarded(edges, first, crossingCost, limited); !errors.Is(err, errRouteStageWorkLimit) {
		t.Fatalf("limited route cost error = %v, want route-stage work limit", err)
	}
}

func TestEstimateRouteCostGuardedChargesEdgesWithoutSegments(t *testing.T) {
	edges := make(layoutgraph.Edges, 1_000)
	for index := range edges {
		edges[index] = &layoutgraph.Edge{}
	}
	guard, err := newRouteWorkGuard(context.Background(), "route cost", 10)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := estimateRouteCostGuarded(edges, &layoutgraph.Edge{}, 250.0, guard); !errors.Is(err, errRouteStageWorkLimit) {
		t.Fatalf("empty-route scan error = %v, want route-stage work limit", err)
	}
}

// estimateRouteCost and countNonSharedCrossings are the unguarded reference
// for estimateRouteCostGuarded.
func estimateRouteCost(edges layoutgraph.Edges, edge *layoutgraph.Edge, crossingCost float64) float64 {
	cost := edge.Length()
	cost *= math.Pow(turnPenalty, float64(len(edge.Points)-2))

	var crossingCount int64
	for _, otherEdge := range edges {
		if otherEdge == nil || otherEdge == edge || otherEdge.IsInvisible {
			continue
		}
		crossingCount += countNonSharedCrossings(edge, otherEdge)
	}
	cost += crossingCost * float64(crossingCount)
	return cost
}

func countNonSharedCrossings(edge, otherEdge *layoutgraph.Edge) int64 {
	var crossingCount int64
	for edgeSegment := 0; edgeSegment < len(edge.Points)-1; edgeSegment++ {
		for otherSegment := 0; otherSegment < len(otherEdge.Points)-1; otherSegment++ {
			if isNonSharedCrossing(edge, otherEdge, edgeSegment, otherSegment) {
				crossingCount++
			}
		}
	}
	return crossingCount
}

func TestTryStraightEdgeFallbackUsesGraphCrossingCostScale(t *testing.T) {
	t.Run("rejects axis-aligned straight shortcut that adds crossing against longer clean detour", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		a := layoutgraph.NewNode(1, 80, 60)
		b := layoutgraph.NewNode(2, 80, 60)
		u := layoutgraph.NewNode(3, 40, 40)
		v := layoutgraph.NewNode(4, 40, 40)
		a.TopLeft = geo.NewPoint(0, 100)
		b.TopLeft = geo.NewPoint(280, 100)
		u.TopLeft = geo.NewPoint(160, 0)
		v.TopLeft = geo.NewPoint(160, 220)
		for _, n := range []*layoutgraph.Node{a, b, u, v} {
			g.AddNewNodeToContainer(nil, n)
		}
		edge := g.Connect(a, b)
		// Clean 4-point orthogonal detour going below v (0 crossings).
		orig := []*geo.Point{
			geo.NewPoint(40, 160),
			geo.NewPoint(40, 300),
			geo.NewPoint(320, 300),
			geo.NewPoint(320, 160),
		}
		edge.Points = orig
		// Unrelated vertical wire bisecting the straight corridor between a and b.
		barrier := g.Connect(u, v)
		barrier.Points = []*geo.Point{geo.NewPoint(180, 40), geo.NewPoint(180, 220)}
		g.RestoreRoutingCosts(layoutgraph.RoutingCostState{Crossing: 2000})

		guard, err := newRouteWorkGuard(context.Background(), "StraightEdgesFallback", maxRouteStageWorkUnits)
		if err != nil {
			t.Fatal(err)
		}
		changed, err := tryStraightEdgeFallbackGuarded(g, edge, guard)
		if err != nil {
			t.Fatal(err)
		}
		if changed {
			t.Fatalf("expected crossing straight shortcut to be rejected, got points %v", edge.Points)
		}
	})

	t.Run("preserves short orthogonal route over crossing-dodging diagonal", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		a := layoutgraph.NewNode(1, 80, 60)
		b := layoutgraph.NewNode(2, 80, 60)
		u := layoutgraph.NewNode(3, 40, 40)
		v := layoutgraph.NewNode(4, 40, 40)
		a.TopLeft = geo.NewPoint(0, 0)
		b.TopLeft = geo.NewPoint(200, 180)
		u.TopLeft = geo.NewPoint(220, 0)
		v.TopLeft = geo.NewPoint(320, 0)
		for _, n := range []*layoutgraph.Node{a, b, u, v} {
			g.AddNewNodeToContainer(nil, n)
		}
		edge := g.Connect(a, b)
		edge.Points = []*geo.Point{
			geo.NewPoint(80, 30),
			geo.NewPoint(240, 30),
			geo.NewPoint(240, 180),
		}
		// Wire crosses the orthogonal top elbow at (240, 30) but not the diagonal.
		barrier := g.Connect(u, v)
		barrier.Points = []*geo.Point{geo.NewPoint(240, 0), geo.NewPoint(240, 100)}
		g.RestoreRoutingCosts(layoutgraph.RoutingCostState{Crossing: 2000})

		guard, err := newRouteWorkGuard(context.Background(), "StraightEdgesFallback", maxRouteStageWorkUnits)
		if err != nil {
			t.Fatal(err)
		}
		changed, err := tryStraightEdgeFallbackGuarded(g, edge, guard)
		if err != nil {
			t.Fatal(err)
		}
		if changed {
			t.Fatalf("expected short orthogonal route to stay orthogonal instead of converting to diagonal %v", edge.Points)
		}
	})

	t.Run("invisible edges do not add crossing cost", func(t *testing.T) {
		first := &layoutgraph.Edge{Points: []*geo.Point{geo.NewPoint(0, 0), geo.NewPoint(100, 100)}}
		inv := &layoutgraph.Edge{IsInvisible: true, Points: []*geo.Point{geo.NewPoint(0, 100), geo.NewPoint(100, 0)}}
		guard, err := newRouteWorkGuard(context.Background(), "route cost", maxRouteStageWorkUnits)
		if err != nil {
			t.Fatal(err)
		}
		geoCost, crossingPenalty, err := estimateRouteCostBreakdownGuarded(layoutgraph.Edges{first, inv}, first, 2000, guard)
		if err != nil {
			t.Fatal(err)
		}
		if crossingPenalty != 0 {
			t.Fatalf("expected invisible edge crossing penalty = 0, got %v", crossingPenalty)
		}
		if geoCost != first.Length() {
			t.Fatalf("geoCost = %v, want %v", geoCost, first.Length())
		}
	})

	t.Run("shared-port diagonal and orthogonal edges are symmetrically non-crossing", func(t *testing.T) {
		diag := &layoutgraph.Edge{Points: []*geo.Point{geo.NewPoint(100, 50), geo.NewPoint(220, 170)}}
		orth := &layoutgraph.Edge{Points: []*geo.Point{geo.NewPoint(100, 50), geo.NewPoint(220, 50)}}
		if isNonSharedCrossing(diag, orth, 0, 0) || isNonSharedCrossing(orth, diag, 0, 0) {
			t.Fatalf("shared-port diagonal and orthogonal edges must not count as a crossing in either order")
		}
		interior := &layoutgraph.Edge{Points: []*geo.Point{geo.NewPoint(100, 110), geo.NewPoint(220, 110)}}
		if !isNonSharedCrossing(diag, interior, 0, 0) || !isNonSharedCrossing(interior, diag, 0, 0) {
			t.Fatalf("interior diagonal and orthogonal intersection must count as a crossing in both orders")
		}
	})

	t.Run("tiny 4-point jitter does not discount crossing penalty", func(t *testing.T) {
		build := func(withChicane bool) (*layoutgraph.Graph, *layoutgraph.Edge) {
			g := layoutgraph.NewGraph()
			// a and b face each other strictly horizontally on y=[120,144] (height 24).
			// edge jogs 4px (<= lowerJitterThreshold=5) at x=170:
			//   y=130 for x<=170 (passes above barrier2 at x=165, y=[131,250])
			//   y=134 for x>=170 (passes below barrier1 at x=175, y=[20,133])
			// Any straight line from x=80 to x=260 missing both barriers requires slope > 2/10 = 0.2
			// (dy > 36 > node height 24), so EVERY straight candidate hits barrier0 plus >=1 chicane barrier.
			a := layoutgraph.NewNode(1, 80, 24)
			b := layoutgraph.NewNode(2, 80, 24)
			u0 := layoutgraph.NewNode(3, 20, 20)
			v0 := layoutgraph.NewNode(4, 20, 20)
			a.TopLeft = geo.NewPoint(0, 120)
			b.TopLeft = geo.NewPoint(260, 120)
			u0.TopLeft = geo.NewPoint(190, 0)
			v0.TopLeft = geo.NewPoint(190, 250)
			for _, n := range []*layoutgraph.Node{a, b, u0, v0} {
				g.AddNewNodeToContainer(nil, n)
			}
			edge := g.Connect(a, b)
			edge.Points = []*geo.Point{
				geo.NewPoint(80, 130),
				geo.NewPoint(170, 130),
				geo.NewPoint(170, 134),
				geo.NewPoint(260, 134),
			}
			barrier0 := g.Connect(u0, v0)
			barrier0.Points = []*geo.Point{geo.NewPoint(200, 20), geo.NewPoint(200, 250)}
			if withChicane {
				u1 := layoutgraph.NewNode(5, 20, 20)
				v1 := layoutgraph.NewNode(6, 20, 20)
				u2 := layoutgraph.NewNode(7, 20, 20)
				v2 := layoutgraph.NewNode(8, 20, 20)
				u1.TopLeft = geo.NewPoint(165, 0)
				v1.TopLeft = geo.NewPoint(165, 250)
				u2.TopLeft = geo.NewPoint(155, 0)
				v2.TopLeft = geo.NewPoint(155, 250)
				for _, n := range []*layoutgraph.Node{u1, v1, u2, v2} {
					g.AddNewNodeToContainer(nil, n)
				}
				barrier1 := g.Connect(u1, v1)
				barrier1.Points = []*geo.Point{geo.NewPoint(175, 20), geo.NewPoint(175, 133)}
				barrier2 := g.Connect(u2, v2)
				barrier2.Points = []*geo.Point{geo.NewPoint(165, 131), geo.NewPoint(165, 250)}
			}
			g.RestoreRoutingCosts(layoutgraph.RoutingCostState{Crossing: 2000})
			return g, edge
		}

		// Control: without chicane barriers, the 4px jitter fallback must trigger.
		gCtrl, eCtrl := build(false)
		guardCtrl, err := newRouteWorkGuard(context.Background(), "StraightEdgesFallback", maxRouteStageWorkUnits)
		if err != nil {
			t.Fatal(err)
		}
		if changed, err := tryStraightEdgeFallbackGuarded(gCtrl, eCtrl, guardCtrl); err != nil || !changed {
			t.Fatalf("control without chicane should accept 4px jitter straight fallback (changed=%v, err=%v)", changed, err)
		}

		// With chicane barriers, every straight candidate adds a 2nd crossing and must be rejected.
		g, edge := build(true)
		guard, err := newRouteWorkGuard(context.Background(), "StraightEdgesFallback", maxRouteStageWorkUnits)
		if err != nil {
			t.Fatal(err)
		}
		changed, err := tryStraightEdgeFallbackGuarded(g, edge, guard)
		if err != nil {
			t.Fatal(err)
		}
		if changed {
			t.Fatalf("tiny-jitter fallback wrongly accepted higher-crossing straight line: %v", edge.Points)
		}
	})

	t.Run("tiny 4-point jitter prefers 0-crossing axis-aligned line over center diagonal", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		// a spans y=[100,140] (ports at y=110, 120 center, 130).
		// b spans y=[96,152]  (ports at y=110, 124 center, 138).
		// Center-to-center is a 4px slanted diagonal (120->124), while y=110 is an exact
		// axis-aligned non-center pair. NonCenterPort=50 makes the diagonal cheaper in raw
		// geoCost when penalizeNonOrthogonal is false, yet bestAxis (y=110) must win.
		a := layoutgraph.NewNode(1, 80, 40)
		b := layoutgraph.NewNode(2, 80, 56)
		a.TopLeft = geo.NewPoint(0, 100)
		b.TopLeft = geo.NewPoint(240, 96)
		g.AddNewNodeToContainer(nil, a)
		g.AddNewNodeToContainer(nil, b)
		edge := g.Connect(a, b)
		edge.Points = []*geo.Point{
			geo.NewPoint(80, 120),
			geo.NewPoint(160, 120),
			geo.NewPoint(160, 124),
			geo.NewPoint(240, 124),
		}
		g.RestoreRoutingCosts(layoutgraph.RoutingCostState{Crossing: 2000, NonCenterPort: 50})

		guard, err := newRouteWorkGuard(context.Background(), "StraightEdgesFallback", maxRouteStageWorkUnits)
		if err != nil {
			t.Fatal(err)
		}
		changed, err := tryStraightEdgeFallbackGuarded(g, edge, guard)
		if err != nil {
			t.Fatal(err)
		}
		if !changed {
			t.Fatalf("expected axis-aligned straight replacement to succeed")
		}
		if !isAxisAlignedLine(edge.Points[0], edge.Points[1]) {
			t.Fatalf("expected axis-aligned replacement over diagonal, got %v -> %v", edge.Points[0], edge.Points[1])
		}
	})

	t.Run("axis-aligned straight line wins when ineligible diagonal has lower totalCost", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		// a spans y=[100,180] (ports y=120, 140 center, 160).
		// b spans y=[120,200] (ports y=140, 160 center, 180).
		// barrier at x=160, y=[135,220] crosses both axis-aligned pairs (y=140, y=160) and
		// edge's 3-point route (y=210), while diagonal (80,120)->(240,140) passes x=160 at y=130
		// with 0 crossings (best.totalCost ≈ 665 < bestAxis.totalCost ≈ 2180), but diagonal
		// geoCost (665) >= origGeoCost (322), so diagonal is ineligible and bestAxis must win.
		a := layoutgraph.NewNode(1, 80, 80)
		b := layoutgraph.NewNode(2, 80, 80)
		u := layoutgraph.NewNode(3, 20, 20)
		v := layoutgraph.NewNode(4, 20, 20)
		a.TopLeft = geo.NewPoint(0, 100)
		b.TopLeft = geo.NewPoint(240, 120)
		u.TopLeft = geo.NewPoint(150, 230)
		v.TopLeft = geo.NewPoint(150, 260)
		for _, n := range []*layoutgraph.Node{a, b, u, v} {
			g.AddNewNodeToContainer(nil, n)
		}
		edge := g.Connect(a, b)
		edge.Points = []*geo.Point{
			geo.NewPoint(40, 180),
			geo.NewPoint(40, 210),
			geo.NewPoint(240, 210),
		}
		barrier := g.Connect(u, v)
		barrier.Points = []*geo.Point{geo.NewPoint(160, 135), geo.NewPoint(160, 220)}
		g.RestoreRoutingCosts(layoutgraph.RoutingCostState{Crossing: 2000, NonCenterPort: 20})

		guard, err := newRouteWorkGuard(context.Background(), "StraightEdgesFallback", maxRouteStageWorkUnits)
		if err != nil {
			t.Fatal(err)
		}
		changed, err := tryStraightEdgeFallbackGuarded(g, edge, guard)
		if err != nil {
			t.Fatal(err)
		}
		if !changed {
			t.Fatalf("expected axis-aligned straight line to replace longer 3-point route")
		}
		if !isAxisAlignedLine(edge.Points[0], edge.Points[1]) {
			t.Fatalf("expected axis-aligned straight line (not shadowed by ineligible diagonal), got %v -> %v", edge.Points[0], edge.Points[1])
		}
	})
}

func TestFixClusterEdgeBranchingRejectsCrossingMove(t *testing.T) {
	build := func(withBarriers bool) (*layoutgraph.Graph, *layoutgraph.Edge, *layoutgraph.Edge) {
		g := layoutgraph.NewGraph()
		external := layoutgraph.NewNode(1, 10, 10)
		left := layoutgraph.NewNode(2, 10, 10)
		right := layoutgraph.NewNode(3, 10, 10)
		external.TopLeft = geo.NewPoint(10_000, 10_000)
		left.TopLeft = geo.NewPoint(11_000, 11_000)
		right.TopLeft = geo.NewPoint(12_000, 12_000)
		for _, n := range []*layoutgraph.Node{external, left, right} {
			g.AddNewNodeToContainer(nil, n)
		}

		cluster := &layoutgraph.Cluster{
			Vessel:             layoutgraph.NewNode(4, 10, 10),
			Nodes:              []*layoutgraph.Node{left, right},
			Arrangement:        layoutgraph.Row,
			DesiredArrangement: layoutgraph.Row,
			Graph:              g,
		}
		left.Cluster = cluster
		right.Cluster = cluster

		leftEdge := g.Connect(external, left)
		leftEdge.Points = []*geo.Point{
			geo.NewPoint(0, 0),
			geo.NewPoint(0, -10),
			geo.NewPoint(-100, -10),
			geo.NewPoint(-100, 100),
		}
		rightEdge := g.Connect(external, right)
		rightEdge.Points = []*geo.Point{
			geo.NewPoint(0, 0),
			geo.NewPoint(0, 10),
			geo.NewPoint(100, 10),
			geo.NewPoint(100, -5),
		}

		if withBarriers {
			u := layoutgraph.NewNode(5, 10, 10)
			v := layoutgraph.NewNode(6, 10, 10)
			u.TopLeft = geo.NewPoint(13_000, 13_000)
			v.TopLeft = geo.NewPoint(14_000, 14_000)
			g.AddNewNodeToContainer(nil, u)
			g.AddNewNodeToContainer(nil, v)
			// Moving leftEdge's branch from y=-10 to y=10 crosses bLeft at (-50, 10).
			bLeft := g.Connect(u, v)
			bLeft.Points = []*geo.Point{geo.NewPoint(-50, 0), geo.NewPoint(-50, 20)}
			// Moving rightEdge's branch from y=10 to y=-10 crosses bRight at (50, -10).
			bRight := g.Connect(u, v)
			bRight.Points = []*geo.Point{geo.NewPoint(50, -20), geo.NewPoint(50, 0)}
		}
		g.RestoreRoutingCosts(layoutgraph.RoutingCostState{Crossing: 2000})
		return g, leftEdge, rightEdge
	}

	// Control: without barriers, FixClusterEdgeBranching merges both stems to y=10.
	gCtrl, lCtrl, rCtrl := build(false)
	if err := FixClusterEdgeBranching(context.Background(), gCtrl); err != nil {
		t.Fatal(err)
	}
	if lCtrl.Points[1].Y != 10 || rCtrl.Points[1].Y != 10 {
		t.Fatalf("control branch y coordinates = (%v, %v), want (10, 10)", lCtrl.Points[1].Y, rCtrl.Points[1].Y)
	}

	// With barriers blocking both candidate stems, g.CrossingCost() rejects both moves.
	g, leftEdge, rightEdge := build(true)
	if err := FixClusterEdgeBranching(context.Background(), g); err != nil {
		t.Fatal(err)
	}
	if leftEdge.Points[1].Y != -10 || rightEdge.Points[1].Y != 10 {
		t.Fatalf("FixClusterEdgeBranching moved stems into crossing barriers: (%v, %v), want (-10, 10)",
			leftEdge.Points[1].Y, rightEdge.Points[1].Y)
	}
}
