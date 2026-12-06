package placement

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placementcost"
	"github.com/d2lang/d2/lib/geo"
)

func newSwapTestGraph() *layoutgraph.Graph {
	g := layoutgraph.NewGraph()
	g.NodeToTree = map[*layoutgraph.Node]*layoutgraph.Tree{}
	g.CellSize = 40
	g.RestoreRoutingCosts(layoutgraph.RoutingCostState{
		Turn:          100,
		NonCenterPort: 50,
		Crossing:      2000,
	})
	return g
}

func TestSwapOptimizeAcceptsCrossingReductionWithoutLocalL1Veto(t *testing.T) {
	t.Parallel()

	g := newSwapTestGraph()
	// Fixed anchors t1 (0, 0) and t2 (80, 0).
	t1 := layoutgraph.NewNode(1, 40, 40)
	t1.TopLeft = geo.NewPoint(0, 0)
	t1.FixedTopLeft = geo.NewPoint(0, 0)
	t2 := layoutgraph.NewNode(2, 40, 40)
	t2.TopLeft = geo.NewPoint(80, 0)
	t2.FixedTopLeft = geo.NewPoint(80, 0)

	// Movable siblings a (0, 200) -> t2 (80, 0) and b (300, 200) -> t1 (0, 0).
	// Their edges cross. Swapping a and b eliminates the crossing and lowers
	// global cost, even though a's own local NodeEdgeLength increases (from
	// dx=80 to dx=220), which previously caused the local-L1 veto to block it.
	a := layoutgraph.NewNode(3, 40, 40)
	a.TopLeft = geo.NewPoint(0, 200)
	b := layoutgraph.NewNode(4, 40, 40)
	b.TopLeft = geo.NewPoint(300, 200)
	for _, n := range []*layoutgraph.Node{t1, t2, a, b} {
		g.AddNewNodeToContainer(nil, n)
	}
	g.Connect(a, t2)
	g.Connect(b, t1)

	beforeX, err := placementcost.GraphEdgeCrossings(context.Background(), g)
	if err != nil {
		t.Fatal(err)
	}
	if beforeX != 1 {
		t.Fatalf("expected 1 initial crossing, got %d", beforeX)
	}

	opts := placementcost.EdgeLengthOptions{IncludeNodeSizes: true, PenalizeDirection: true}
	localBefore, err := placementcost.NodeEdgeLength(context.Background(), a, opts)
	if err != nil {
		t.Fatal(err)
	}

	swapped, err := swapOptimize(context.Background(), layoutgraph.Nodes{a}, g)
	if err != nil {
		t.Fatal(err)
	}
	if !swapped {
		t.Fatal("expected swapOptimize to accept crossing-reducing swap despite local L1 increase on a")
	}

	afterX, err := placementcost.GraphEdgeCrossings(context.Background(), g)
	if err != nil {
		t.Fatal(err)
	}
	if afterX != 0 {
		t.Fatalf("expected 0 crossings after swap, got %d", afterX)
	}
	localAfter, err := placementcost.NodeEdgeLength(context.Background(), a, opts)
	if err != nil {
		t.Fatal(err)
	}
	if localAfter <= localBefore {
		t.Fatalf("fixture sanity check failed: expected a's local length to increase (%.1f -> %.1f)", localBefore, localAfter)
	}
}

func TestSwapOptimizeSwapsContainersWithLeakyCrossDepthCrossings(t *testing.T) {
	t.Parallel()

	g := newSwapTestGraph()
	// Two containers c1 and c2 with no direct edges (len(c.Edges) == 0) whose
	// interior children have crossing cross-depth edges to fixed root anchors.
	t1 := layoutgraph.NewNode(1, 40, 40)
	t1.TopLeft = geo.NewPoint(60, 0)
	t1.FixedTopLeft = geo.NewPoint(60, 0)
	t2 := layoutgraph.NewNode(2, 40, 40)
	t2.TopLeft = geo.NewPoint(460, 0)
	t2.FixedTopLeft = geo.NewPoint(460, 0)
	g.AddNewNodeToContainer(nil, t1)
	g.AddNewNodeToContainer(nil, t2)

	c1 := layoutgraph.NewNode(3, 160, 160)
	c1.TopLeft = geo.NewPoint(0, 300)
	c2 := layoutgraph.NewNode(4, 160, 160)
	c2.TopLeft = geo.NewPoint(400, 300)
	g.AddNewNodeToContainer(nil, c1)
	g.AddNewNodeToContainer(nil, c2)

	a := layoutgraph.NewNode(5, 40, 40)
	a.TopLeft = geo.NewPoint(60, 360)
	b := layoutgraph.NewNode(6, 40, 40)
	b.TopLeft = geo.NewPoint(460, 360)
	g.AddNewNodeToContainer(c1, a)
	g.AddNewNodeToContainer(c2, b)
	if c1.Overlaps(c2.Box) {
		t.Fatal("fixture sanity check failed: c1 and c2 must not overlap before swap")
	}

	// Cross-depth edges a (depth 1) -> t2 (depth 0) and b (depth 1) -> t1 (depth 0).
	g.Connect(a, t2)
	g.Connect(b, t1)

	beforeX, err := placementcost.GraphEdgeCrossings(context.Background(), g)
	if err != nil {
		t.Fatal(err)
	}
	if beforeX != 1 {
		t.Fatalf("expected 1 initial cross-depth crossing, got %d", beforeX)
	}

	swapped, err := swapOptimize(context.Background(), layoutgraph.Nodes{c1}, g)
	if err != nil {
		t.Fatal(err)
	}
	if !swapped {
		t.Fatal("expected swapOptimize to swap containers c1 and c2 to untangle cross-depth edges")
	}
	afterX, err := placementcost.GraphEdgeCrossings(context.Background(), g)
	if err != nil {
		t.Fatal(err)
	}
	if afterX != 0 {
		t.Fatalf("expected 0 crossings after container swap, got %d", afterX)
	}
}

func TestSwapOptimizeSwapsLeakyContainersOnSameCrossingLengthReduction(t *testing.T) {
	t.Parallel()

	g := newSwapTestGraph()
	// Single fixed anchor t1 at x=460; c1 (holding a -> t1) starts at x=0
	// while unrelated empty container c2 sits at x=400. Crossings are 0 before
	// and after; swapping c1 and c2 strictly reduces global edge length.
	// Previously, containers with len(Edges)==0 relied on fragile == 0 sentinel
	// fallthrough branches.
	t1 := layoutgraph.NewNode(1, 40, 40)
	t1.TopLeft = geo.NewPoint(460, 0)
	t1.FixedTopLeft = geo.NewPoint(460, 0)
	g.AddNewNodeToContainer(nil, t1)

	c1 := layoutgraph.NewNode(2, 160, 160)
	c1.TopLeft = geo.NewPoint(0, 300)
	c2 := layoutgraph.NewNode(3, 160, 160)
	c2.TopLeft = geo.NewPoint(400, 300)
	g.AddNewNodeToContainer(nil, c1)
	g.AddNewNodeToContainer(nil, c2)

	a := layoutgraph.NewNode(4, 40, 40)
	a.TopLeft = geo.NewPoint(60, 360)
	g.AddNewNodeToContainer(c1, a)
	g.Connect(a, t1)

	swapped, err := swapOptimize(context.Background(), layoutgraph.Nodes{c1}, g)
	if err != nil {
		t.Fatal(err)
	}
	if !swapped {
		t.Fatal("expected swapOptimize to swap leaky container c1 closer to t1 at 0 crossings")
	}
	if c1.TopLeft.X != 400 || c2.TopLeft.X != 0 {
		t.Fatalf("unexpected container positions after swap: c1.X=%.0f c2.X=%.0f; want c1.X=400 c2.X=0", c1.TopLeft.X, c2.TopLeft.X)
	}
}

func TestSwapOptimizeEvaluatesSwapAndSmartSwapIndependently(t *testing.T) {
	t.Parallel()

	// Construct unequal-width siblings a (width 160 at x=0) and b (width 40 at x=260),
	// with a fixed blocker at x=190 so:
	// - swapPositions puts a at x=260 (clear of blocker x=[190,230]) and b at x=0 (clear) -> VALID
	// - smartSwapPositions puts a at x = 260+40-160 = 140..300 (OVERLAPS blocker x=[190,230]) -> REJECTED
	// Also test the reverse where swapPositions collides and smartSwapPositions succeeds.
	t.Run("swapPositions-succeeds-when-smartSwap-collides", func(t *testing.T) {
		g := newSwapTestGraph()
		t1 := layoutgraph.NewNode(1, 40, 40)
		t1.TopLeft = geo.NewPoint(20, 0)
		t1.FixedTopLeft = geo.NewPoint(20, 0)
		t2 := layoutgraph.NewNode(2, 40, 40)
		t2.TopLeft = geo.NewPoint(320, 0)
		t2.FixedTopLeft = geo.NewPoint(320, 0)

		a := layoutgraph.NewNode(3, 160, 40)
		a.TopLeft = geo.NewPoint(0, 200)
		b := layoutgraph.NewNode(4, 40, 40)
		b.TopLeft = geo.NewPoint(260, 200)
		blocker := layoutgraph.NewNode(5, 40, 40)
		blocker.TopLeft = geo.NewPoint(190, 200)
		blocker.FixedTopLeft = geo.NewPoint(190, 200)

		for _, n := range []*layoutgraph.Node{t1, t2, a, b, blocker} {
			g.AddNewNodeToContainer(nil, n)
		}
		g.Connect(a, t2)
		g.Connect(b, t1)

		swapped, err := swapOptimize(context.Background(), layoutgraph.Nodes{a}, g)
		if err != nil {
			t.Fatal(err)
		}
		if !swapped {
			t.Fatal("expected swapPositions to succeed when smartSwapPositions collides")
		}
		afterX, err := placementcost.GraphEdgeCrossings(context.Background(), g)
		if err != nil {
			t.Fatal(err)
		}
		if afterX != 0 {
			t.Fatalf("expected 0 crossings after swapPositions, got %d", afterX)
		}
		if a.TopLeft.X != 260 || b.TopLeft.X != 0 {
			t.Fatalf("unexpected final positions a.X=%.0f b.X=%.0f; want a.X=260 b.X=0", a.TopLeft.X, b.TopLeft.X)
		}
	})

	t.Run("smartSwap-succeeds-when-swapPositions-collides", func(t *testing.T) {
		g := newSwapTestGraph()
		t1 := layoutgraph.NewNode(1, 40, 40)
		t1.TopLeft = geo.NewPoint(20, 0)
		t1.FixedTopLeft = geo.NewPoint(20, 0)
		t2 := layoutgraph.NewNode(2, 40, 40)
		t2.TopLeft = geo.NewPoint(320, 0)
		t2.FixedTopLeft = geo.NewPoint(320, 0)

		a := layoutgraph.NewNode(3, 160, 40)
		a.TopLeft = geo.NewPoint(0, 200)
		b := layoutgraph.NewNode(4, 40, 40)
		b.TopLeft = geo.NewPoint(260, 200)
		// Blocker at x=330 blocks swapPositions (a at x=260..420), while
		// smartSwapPositions places a at x=140..300 (clear of x=330).
		blocker := layoutgraph.NewNode(5, 40, 40)
		blocker.TopLeft = geo.NewPoint(330, 200)
		blocker.FixedTopLeft = geo.NewPoint(330, 200)

		for _, n := range []*layoutgraph.Node{t1, t2, a, b, blocker} {
			g.AddNewNodeToContainer(nil, n)
		}
		g.Connect(a, t2)
		g.Connect(b, t1)

		swapped, err := swapOptimize(context.Background(), layoutgraph.Nodes{a}, g)
		if err != nil {
			t.Fatal(err)
		}
		if !swapped {
			t.Fatal("expected smartSwapPositions to succeed when swapPositions collides")
		}
		afterX, err := placementcost.GraphEdgeCrossings(context.Background(), g)
		if err != nil {
			t.Fatal(err)
		}
		if afterX != 0 {
			t.Fatalf("expected 0 crossings after smartSwapPositions, got %d", afterX)
		}
		if a.TopLeft.X != 140 || b.TopLeft.X != 0 {
			t.Fatalf("unexpected final positions a.X=%.0f b.X=%.0f; want a.X=140 b.X=0", a.TopLeft.X, b.TopLeft.X)
		}
	})

	t.Run("no-branch-lock-in-when-both-commit", func(t *testing.T) {
		// Both swapPositions and smartSwapPositions commit cleanly without collision.
		// Anchor tA at x=200 sits directly above smartSwap(a)'s center (x=220), giving
		// smartSwap strictly smaller localL1 on a than swapPositions (a center x=340).
		// However, a vertical blocker edge between fixed p1(210,120) and p2(210,320)
		// (wait: we use fixed anchor edge crossing smartSwap(a)->tA only!) makes
		// smartSwap introduce a crossing while swapPositions keeps 0 crossings and
		// lowers globalL. Under old branch lock-in (picking solely by localL1),
		// swapPositions was never considered and the swap was rejected.
		g := newSwapTestGraph()
		tA := layoutgraph.NewNode(1, 40, 40)
		tA.TopLeft = geo.NewPoint(200, 0)
		tA.FixedTopLeft = geo.NewPoint(200, 0)
		tB := layoutgraph.NewNode(2, 40, 40)
		tB.TopLeft = geo.NewPoint(0, 0)
		tB.FixedTopLeft = geo.NewPoint(0, 0)

		// Horizontal fixed barrier edge crossL -> crossR at y=120 spanning x=[180, 260]:
		// - Before swap: a center (80, 220) -> tA center (220, 20) passes (150, 120) [misses barrier]
		//                b center (280, 220) -> tB center (20, 20) passes (150, 120) [crosses a->tA => 1 crossing]
		// - smartSwapPositions: a moves to x=140..300 (center 220, 220) -> tA (220, 20) passes (220, 120) [HITS barrier => 1 crossing!]
		//                       b moves to x=0..40 (center 20, 220) -> tB (20, 20) [0 crossings]
		//                       smartSwap has localL1(a) < swapPositions's localL1(a)!
		// - swapPositions:      a moves to x=260..420 (center 340, 220) -> tA (220, 20) passes (280, 120) [MISSES barrier => 0 crossings!]
		//                       b moves to x=0..40 (center 20, 220) -> tB (20, 20) [0 crossings!]
		crossL := layoutgraph.NewNode(6, 20, 20)
		crossL.TopLeft = geo.NewPoint(170, 110)
		crossL.FixedTopLeft = geo.NewPoint(170, 110)
		crossR := layoutgraph.NewNode(7, 20, 20)
		crossR.TopLeft = geo.NewPoint(250, 110)
		crossR.FixedTopLeft = geo.NewPoint(250, 110)

		a := layoutgraph.NewNode(3, 160, 40)
		a.TopLeft = geo.NewPoint(0, 200)
		b := layoutgraph.NewNode(4, 40, 40)
		b.TopLeft = geo.NewPoint(260, 200)

		for _, n := range []*layoutgraph.Node{tA, tB, crossL, crossR, a, b} {
			g.AddNewNodeToContainer(nil, n)
		}
		g.Connect(a, tA)
		g.Connect(b, tB)
		g.Connect(crossL, crossR)

		beforeX, err := placementcost.GraphEdgeCrossings(context.Background(), g)
		if err != nil {
			t.Fatal(err)
		}
		if beforeX != 1 {
			t.Fatalf("fixture sanity check: expected 1 initial crossing, got %d", beforeX)
		}

		swapped, err := swapOptimize(context.Background(), layoutgraph.Nodes{a}, g)
		if err != nil {
			t.Fatal(err)
		}
		if !swapped {
			t.Fatal("expected swapPositions to be accepted even though smartSwapPositions had smaller localL1")
		}
		afterX, err := placementcost.GraphEdgeCrossings(context.Background(), g)
		if err != nil {
			t.Fatal(err)
		}
		if afterX != 0 {
			t.Fatalf("expected 0 crossings after choosing swapPositions over smartSwapPositions, got %d", afterX)
		}
		if a.TopLeft.X != 260 || b.TopLeft.X != 0 {
			t.Fatalf("expected swapPositions result (a.X=260, b.X=0), got a.X=%.0f b.X=%.0f", a.TopLeft.X, b.TopLeft.X)
		}
	})
}
