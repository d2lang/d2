package placementcost

import (
	"context"
	"math"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func diamondCostFixture(t *testing.T) (*layoutgraph.Graph, *layoutgraph.Node, *layoutgraph.Node) {
	t.Helper()
	g := layoutgraph.NewGraph()
	g.CellSize = 40
	d := g.AddNode(layoutgraph.NewNode(1, 200, 90))
	d.SetShape("Diamond")
	d.TopLeft = geo.NewPoint(0, 0)

	r := g.AddNode(layoutgraph.NewNode(2, 100, 60))
	r.TopLeft = geo.NewPoint(50, 150) // centered under d (cx=100)

	e := layoutgraph.NewEdge(d, r)
	e.TargetArrowhead = layoutgraph.TriangleArrowhead
	d.Edges = append(d.Edges, e)
	r.Edges = append(r.Edges, e)
	g.AddEdge(e)
	g.ResetTurnCost()
	return g, d, r
}

func TestDiamondCardinalEdgeAdjustmentPrefersCornerAlignment(t *testing.T) {
	g, d, r := diamondCostFixture(t)
	turnCost := g.TurnCost

	// 1. Centered under diamond bottom corner: zero extra cost.
	nVal, aVal, extraAligned, ok := diamondCardinalEdgeAdjustment(geo.Top, d, r, turnCost)
	if !ok {
		t.Fatalf("expected diamond adjustment to apply")
	}
	if extraAligned != 0 {
		t.Fatalf("aligned diamond edge extraCost = %v, want 0", extraAligned)
	}
	if nVal.X != 100 || aVal.X != 100 {
		t.Fatalf("aligned anchor X = (%v, %v), want (100, 100)", nVal.X, aVal.X)
	}

	// 2. Shifted right by 30px: diamond corner (x=100) still hits rect face [80..180],
	//    so cost increases smoothly (0.5 * delta) without a full turn penalty.
	r.TopLeft = geo.NewPoint(80, 150)
	_, _, extraInside, ok := diamondCardinalEdgeAdjustment(geo.Top, d, r, turnCost)
	if !ok {
		t.Fatalf("expected diamond adjustment to apply")
	}
	if math.Abs(extraInside-15.0) > 1e-6 {
		t.Fatalf("off-center inside-face extraCost = %v, want 15", extraInside)
	}

	// 3. Shifted right by 80px: rect is [130..230], overlapping diamond bbox [0..200]
	//    on its sloped side, while diamond corner (x=100) misses rect face.
	r.TopLeft = geo.NewPoint(130, 150)
	_, _, extraMissed, ok := diamondCardinalEdgeAdjustment(geo.Top, d, r, turnCost)
	if !ok {
		t.Fatalf("expected diamond adjustment to apply")
	}
	if extraMissed < turnCost()+80-1e-6 || extraMissed <= extraInside {
		t.Fatalf("missed-corner extraCost = %v, want >= %v and > %v", extraMissed, turnCost()+80, extraInside)
	}

	// 4. Non-diamond pair is untouched.
	sq := layoutgraph.NewNode(3, 100, 60)
	sq.TopLeft = geo.NewPoint(0, 0)
	if _, _, _, ok := diamondCardinalEdgeAdjustment(geo.Top, sq, r, turnCost); ok {
		t.Fatalf("expected non-diamond pair to return ok=false")
	}
}

func TestDiamondCornerCongestionSpreadsNeighborsAndZeroAllocs(t *testing.T) {
	g := layoutgraph.NewGraph()
	g.CellSize = 40
	d := g.AddNode(layoutgraph.NewNode(1, 200, 90))
	d.SetShape("Diamond")
	d.TopLeft = geo.NewPoint(-100, -45) // center (0, 0)

	a := g.AddNode(layoutgraph.NewNode(2, 80, 50))
	a.TopLeft = geo.NewPoint(-80, -160) // Top quadrant
	b := g.AddNode(layoutgraph.NewNode(3, 80, 50))
	b.TopLeft = geo.NewPoint(10, -160) // Also Top quadrant

	sD := &edgeScratch{}
	for _, nbr := range []*layoutgraph.Node{a, b} {
		e := layoutgraph.NewEdge(d, nbr)
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
		d.Edges = append(d.Edges, e)
		nbr.Edges = append(nbr.Edges, e)
		g.AddEdge(e)
		sD.nRepl = append(sD.nRepl, d)
		sD.aRepl = append(sD.aRepl, nbr)
	}
	g.ResetTurnCost()

	crowded := diamondCornerCongestionCost(d, sD)
	if crowded <= 0 {
		t.Fatalf("expected positive congestion when two neighbors share Top quadrant, got %v", crowded)
	}

	// Moving neighbor b also feels congestion on adjacent diamond d.
	sB := &edgeScratch{
		nRepl: []*layoutgraph.Node{b},
		aRepl: []*layoutgraph.Node{d},
	}
	nbrCrowded := diamondCornerCongestionCost(b, sB)
	if nbrCrowded <= 0 {
		t.Fatalf("expected moving neighbor to feel adjacent diamond congestion, got %v", nbrCrowded)
	}

	// Move b to the Right quadrant: congestion drops to 0 for both d and b.
	b.TopLeft = geo.NewPoint(160, -25)
	if got := diamondCornerCongestionCost(d, sD); got != 0 {
		t.Fatalf("expected zero congestion after spreading to Right corner, got %v", got)
	}
	if got := diamondCornerCongestionCost(b, sB); got != 0 {
		t.Fatalf("expected zero neighbor congestion after spreading to Right corner, got %v", got)
	}

	if allocs := testing.AllocsPerRun(100, func() {
		_ = diamondCornerCongestionCost(d, sD)
		_ = diamondCornerCongestionCost(b, sB)
	}); allocs != 0 {
		t.Fatalf("diamondCornerCongestionCost allocated %v times per run, want 0", allocs)
	}
}

func TestDiamondScorerMonotonicityAndReferenceParity(t *testing.T) {
	_, d, r := diamondCostFixture(t)
	r.TopLeft = geo.NewPoint(130, 150)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	opts := EdgeLengthOptions{IncludeNodeSizes: true, EnforceMinimumGap: true, PenalizeDirection: true}
	scorer := NewNodeEdgeLengthScorer(d, opts)
	defer scorer.Close()

	full, err := scorer.Score(ctx)
	if err != nil {
		t.Fatalf("Score: %v", err)
	}
	// Reference parity check.
	poll := newScoringPoll(ctx)
	ref, err := referenceEvaluateNodeEdgeLength(&poll, d, opts, scorer.scratch, scorer.setup)
	if err != nil {
		t.Fatalf("referenceEvaluateNodeEdgeLength: %v", err)
	}
	if math.Abs(full-ref) > 1e-6 {
		t.Fatalf("evaluateNodeEdgeLength (%v) != reference (%v)", full, ref)
	}
	// ScoreUnlessAbove exactness check.
	above, err := scorer.ScoreUnlessAbove(ctx, 0, full-1)
	if err != nil {
		t.Fatalf("ScoreUnlessAbove(below): %v", err)
	}
	if geo.PrecisionCompare(above, full-1, geo.PRECISION) != 1 {
		t.Fatalf("ScoreUnlessAbove(%v) = %v, want > bound", full-1, above)
	}
	exact, err := scorer.ScoreUnlessAbove(ctx, 0, full+1)
	if err != nil {
		t.Fatalf("ScoreUnlessAbove(above): %v", err)
	}
	if math.Abs(exact-full) > 1e-6 {
		t.Fatalf("ScoreUnlessAbove(%v) = %v, want exact %v", full+1, exact, full)
	}
}
