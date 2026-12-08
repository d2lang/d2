package placementcost

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func buildAnchoredHostGraph(t *testing.T, swapped bool) (*layoutgraph.Graph, *layoutgraph.Node, *layoutgraph.Node, *layoutgraph.Node) {
	t.Helper()
	g := layoutgraph.NewGraph()
	g.CellSize = 40

	browser := layoutgraph.NewNode(1, 400, 180)
	browser.TopLeft = geo.NewPoint(0, 0)
	browser.RigidSize = true
	g.AddNewNodeToContainer(nil, browser)

	owner := layoutgraph.NewNode(2, 100, 80)
	worker := layoutgraph.NewNode(3, 300, 160)
	worker.RigidSize = true
	if swapped {
		// Crossing configuration: worker under browser.page (left), owner under browser.store (right).
		worker.TopLeft = geo.NewPoint(-40, 260)
		owner.TopLeft = geo.NewPoint(300, 260)
	} else {
		// Clean configuration: owner under browser.page (left), worker under browser.store (right).
		owner.TopLeft = geo.NewPoint(20, 260)
		worker.TopLeft = geo.NewPoint(220, 260)
	}
	g.AddNewNodeToContainer(nil, owner)
	g.AddNewNodeToContainer(nil, worker)

	e1 := g.Connect(owner, browser)
	e1.ID = 101
	e1.IsNestedProxy = true
	e1.TargetArrowhead = layoutgraph.TriangleArrowhead
	e1.ToAnchor = layoutgraph.NestedAnchor{
		ID: "browser.page", X: 20, Y: 50, Width: 140, Height: 80, Valid: true,
	}

	e2 := g.Connect(browser, worker)
	e2.ID = 102
	e2.IsNestedProxy = true
	e2.TargetArrowhead = layoutgraph.TriangleArrowhead
	e2.FromAnchor = layoutgraph.NestedAnchor{
		ID: "browser.store", X: 240, Y: 50, Width: 140, Height: 80, Valid: true,
	}
	e2.ToAnchor = layoutgraph.NestedAnchor{
		ID: "worker.api", X: 20, Y: 40, Width: 120, Height: 80, Valid: true,
	}

	return g, browser, owner, worker
}

func TestNestedAnchorCrossingsAndSessionParity(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	gCross, _, ownerCross, workerCross := buildAnchoredHostGraph(t, true)
	gotCrossings, err := GraphEdgeCrossings(ctx, gCross)
	if err != nil {
		t.Fatal(err)
	}
	if gotCrossings != 1 {
		t.Fatalf("swapped anchored hosts GraphEdgeCrossings = %d, want 1", gotCrossings)
	}
	gotAnchorCrossings, err := NestedAnchorCrossings(ctx, gCross)
	if err != nil {
		t.Fatal(err)
	}
	if gotAnchorCrossings != 1 {
		t.Fatalf("swapped anchored hosts NestedAnchorCrossings = %d, want 1", gotAnchorCrossings)
	}

	opts := EdgeLengthOptions{IncludeNodeSizes: true, PenalizeDirection: true}
	sess := NewEdgeLengthSession(gCross, opts)
	defer sess.Close()
	baseLen, err := sess.EdgeLengthBase(ctx)
	if err != nil {
		t.Fatal(err)
	}
	plainCrossLen, err := EdgeLength(ctx, gCross, opts)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(baseLen-plainCrossLen) > 1e-6 {
		t.Fatalf("session base EdgeLength = %v, plain = %v", baseLen, plainCrossLen)
	}

	// Move owner and worker into the non-crossing configuration inside the same session.
	ownerCross.TopLeft = geo.NewPoint(20, 260)
	workerCross.TopLeft = geo.NewPoint(220, 260)

	sessLen, err := sess.EdgeLength(ctx)
	if err != nil {
		t.Fatal(err)
	}
	plainCleanLen, err := EdgeLength(ctx, gCross, opts)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(sessLen-plainCleanLen) > 1e-6 {
		t.Fatalf("session trial EdgeLength = %v, plain = %v", sessLen, plainCleanLen)
	}
	sessCrossings, err := sess.GraphEdgeCrossings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if sessCrossings != 0 {
		t.Fatalf("clean anchored hosts session GraphEdgeCrossings = %d, want 0", sessCrossings)
	}
	if !(plainCleanLen < plainCrossLen) {
		t.Fatalf("clean anchored EdgeLength (%v) should be strictly less than crossing (%v)", plainCleanLen, plainCrossLen)
	}

	// Verify exact parity between evaluateNodeEdgeLength and referenceEvaluateNodeEdgeLength.
	for _, n := range gCross.Nodes {
		s := scratchPool.Get()
		p := newScoringPoll(ctx)
		setup, err := prepareNodeEdgeLength(&p, n, opts, s)
		if err != nil {
			putEdgeScratch(s)
			t.Fatal(err)
		}
		got, err := evaluateNodeEdgeLength(&p, n, opts, s, setup)
		if err != nil {
			putEdgeScratch(s)
			t.Fatal(err)
		}
		ref, err := referenceEvaluateNodeEdgeLength(&p, n, opts, s, setup)
		putEdgeScratch(s)
		if err != nil {
			t.Fatal(err)
		}
		if math.Abs(got-ref) > 1e-9 {
			t.Fatalf("node %d evaluateNodeEdgeLength = %v, reference = %v", n.ID, got, ref)
		}
	}
}

func TestNestedAnchorAbductedOuterContainerAndSweepScorer(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	// Scenario 1: outer container `app` contains rigid nested host `browser`.
	// Edge `owner -> browser` is abducted onto `app`.
	g := layoutgraph.NewGraph()
	g.CellSize = 40

	app := layoutgraph.NewNode(1, 600, 300)
	app.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(nil, app)

	browser := layoutgraph.NewNode(2, 400, 180)
	browser.TopLeft = geo.NewPoint(180, 100)
	browser.RigidSize = true
	g.AddNewNodeToContainer(app, browser)

	owner := layoutgraph.NewNode(3, 100, 80)
	owner.TopLeft = geo.NewPoint(200, 360)
	g.AddNewNodeToContainer(nil, owner)

	e := g.Connect(owner, app)
	e.ID = 201
	e.IsNestedProxy = true
	e.TargetArrowhead = layoutgraph.TriangleArrowhead
	e.ToAnchor = layoutgraph.NestedAnchor{
		ID: "app.browser.page", X: 20, Y: 40, Width: 100, Height: 60, Valid: true,
	}

	// Without abductions: `app` is a container, so anchor must NOT be applied to `app.TopLeft`.
	if got := edgeEndpointCenter(app, e.ToAnchor); got != *app.Center() {
		t.Fatalf("edgeEndpointCenter on abducted container = %v, want container center %v", got, *app.Center())
	}
	optsPlain := EdgeLengthOptions{IncludeNodeSizes: true, PenalizeDirection: true}
	lenAbducted, err := NodeEdgeLength(ctx, owner, optsPlain)
	if err != nil {
		t.Fatal(err)
	}
	// Compare against an identical unanchored edge to `app`.
	savedAnchor := e.ToAnchor
	e.ToAnchor = layoutgraph.NestedAnchor{}
	lenUnanchoredApp, err := NodeEdgeLength(ctx, owner, optsPlain)
	if err != nil {
		t.Fatal(err)
	}
	e.ToAnchor = savedAnchor
	if math.Abs(lenAbducted-lenUnanchoredApp) > 1e-9 {
		t.Fatalf("abducted container edge length = %v, want unanchored container length %v", lenAbducted, lenUnanchoredApp)
	}

	// With abduction restoring `OriginallyTo: browser` (leaf): anchor MUST be applied relative to `browser`.
	optsRestored := EdgeLengthOptions{
		IncludeNodeSizes:  true,
		PenalizeDirection: true,
		EdgeAbductions: []*layoutgraph.EdgeAbduction{{
			Edge:         e,
			CurrentFrom:  owner,
			CurrentTo:    app,
			OriginallyTo: browser,
		}},
	}
	lenRestored, err := NodeEdgeLength(ctx, owner, optsRestored)
	if err != nil {
		t.Fatal(err)
	}
	e.ToAnchor = layoutgraph.NestedAnchor{}
	lenRestoredNoAnchor, err := NodeEdgeLength(ctx, owner, optsRestored)
	if err != nil {
		t.Fatal(err)
	}
	e.ToAnchor = savedAnchor
	if math.Abs(lenRestored-lenRestoredNoAnchor) < 1e-6 {
		t.Fatalf("restored leaf anchor had no effect: anchored=%v unanchored=%v", lenRestored, lenRestoredNoAnchor)
	}

	// Scenario 2: sweep scorer + ScoreUnlessAbove parity with an obstacle present.
	gSweep, _, ownerSweep, _ := buildAnchoredHostGraph(t, true)
	blocker := layoutgraph.NewNode(99, 80, 80)
	blocker.TopLeft = geo.NewPoint(140, 200)
	gSweep.AddNewNodeToContainer(nil, blocker)

	scorer := NewNodeEdgeLengthSweepScorer(ownerSweep, optsPlain)
	defer scorer.Close()
	for _, x := range []float64{20, 140, 300} {
		ownerSweep.TopLeft = geo.NewPoint(x, 260)
		gotSweep, err := scorer.Score(ctx)
		if err != nil {
			t.Fatal(err)
		}
		wantPlain, err := NodeEdgeLength(ctx, ownerSweep, optsPlain)
		if err != nil {
			t.Fatal(err)
		}
		if math.Abs(gotSweep-wantPlain) > 1e-9 {
			t.Fatalf("x=%v sweep score = %v, plain = %v", x, gotSweep, wantPlain)
		}
		gotBound, err := scorer.ScoreUnlessAbove(ctx, 0, wantPlain+100)
		if err != nil {
			t.Fatal(err)
		}
		if math.Abs(gotBound-wantPlain) > 1e-9 {
			t.Fatalf("x=%v ScoreUnlessAbove = %v, plain = %v", x, gotBound, wantPlain)
		}
	}
}
