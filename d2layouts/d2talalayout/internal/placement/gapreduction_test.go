package placement

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/d2lang/d2/lib/geo"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/grouping"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placementcost"
)

func TestGapNormalizationBasic(t *testing.T) {
	ctx := withTestLogger(context.Background(), t)
	graph := layoutgraph.NewGraph()

	a := layoutgraph.NewNode(1, 10, 10)
	a.TopLeft = geo.NewPoint(0, 0)

	b := layoutgraph.NewNode(2, 10, 10)
	b.TopLeft = geo.NewPoint(1000, 0)

	graph.AddNode(a)
	graph.AddNode(b)
	graph.Connect(a, b)

	txn := mustNewTransaction(t, graph, layoutgraph.TransactionOptions{AffectContainers: true})
	_, _ = gapNormalization(ctx, layoutgraph.Nodes(graph.Nodes), txn, graph, gapNormalizationOptions{
		axis:      horizontalAxis,
		direction: forwardDirection,
	})

	assert.Equal(t, a.TopLeft.X+a.Width+placementcost.IdealGapSize, b.TopLeft.X)
}

func TestGapNormalizationRejectsIncompleteOptions(t *testing.T) {
	graph := layoutgraph.NewGraph()
	txn := mustNewTransaction(t, graph, layoutgraph.TransactionOptions{AffectContainers: true})
	tests := []struct {
		name    string
		options gapNormalizationOptions
	}{
		{name: "missing axis", options: gapNormalizationOptions{direction: forwardDirection}},
		{name: "missing direction", options: gapNormalizationOptions{axis: horizontalAxis}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := gapNormalization(context.Background(), nil, txn, graph, test.options); err == nil {
				t.Fatal("gap normalization accepted incomplete options")
			}
		})
	}
}

func TestGapNormalizationBothDirections(t *testing.T) {
	ctx := withTestLogger(context.Background(), t)
	graph := layoutgraph.NewGraph()

	a := layoutgraph.NewNode(1, 10, 10)
	a.TopLeft = geo.NewPoint(0, 0)

	b := layoutgraph.NewNode(2, 10, 10)
	b.TopLeft = geo.NewPoint(1000, 0)

	c := layoutgraph.NewNode(3, 10, 10)
	c.TopLeft = geo.NewPoint(1000, 1000)

	graph.AddNode(a)
	graph.AddNode(b)
	graph.AddNode(c)
	graph.Connect(a, b)

	txn := mustNewTransaction(t, graph, layoutgraph.TransactionOptions{AffectContainers: true})
	_, _ = gapNormalization(ctx, layoutgraph.Nodes(graph.Nodes), txn, graph, gapNormalizationOptions{
		axis:      horizontalAxis,
		direction: forwardDirection,
	})
	_, _ = gapNormalization(ctx, layoutgraph.Nodes(graph.Nodes), txn, graph, gapNormalizationOptions{
		axis:      verticalAxis,
		direction: forwardDirection,
	})

	assert.Equal(t, a.TopLeft.X+a.Width+placementcost.IdealGapSize, b.TopLeft.X)
	assert.Equal(t, 0.0, b.TopLeft.Y)
	assert.Equal(t, 1000.0, c.TopLeft.X)
	assert.Equal(t, 1000.0, c.TopLeft.Y)
}

func TestGapNormalizationMovesConnectedSubgraphTogether(t *testing.T) {
	ctx := withTestLogger(context.Background(), t)
	graph := layoutgraph.NewGraph()

	a := layoutgraph.NewNode(1, 10, 100)
	a.TopLeft = geo.NewPoint(0, 0)

	b := layoutgraph.NewNode(2, 10, 10)
	b.TopLeft = geo.NewPoint(1000, 0)

	c := layoutgraph.NewNode(3, 10, 10)
	c.TopLeft = geo.NewPoint(2000, 0)

	graph.AddNode(a)
	graph.AddNode(b)
	graph.AddNode(c)
	graph.Connect(a, b)
	graph.Connect(a, c)
	graph.Connect(b, c)
	originalBCGap := c.TopLeft.X - b.TopLeft.X

	txn := mustNewTransaction(t, graph, layoutgraph.TransactionOptions{AffectContainers: true})
	_, _ = gapNormalization(ctx, layoutgraph.Nodes(graph.Nodes), txn, graph, gapNormalizationOptions{
		axis:      horizontalAxis,
		direction: forwardDirection,
	})

	assert.Equal(t, a.TopLeft.X+a.Width+placementcost.IdealGapSize, b.TopLeft.X)
	assert.Equal(t, 1000.0, originalBCGap)
	assert.Equal(t, originalBCGap, c.TopLeft.X-b.TopLeft.X)
}

func TestGapNormalizationWithContainer(t *testing.T) {
	ctx := withTestLogger(context.Background(), t)
	graph := layoutgraph.NewGraph()

	a := layoutgraph.NewNode(1, 10, 100)
	a.TopLeft = geo.NewPoint(100, 100)

	b := layoutgraph.NewNode(2, 10, 10)
	b.TopLeft = geo.NewPoint(1000, 100)

	c := layoutgraph.NewNode(3, 2000, 3000)
	c.TopLeft = geo.NewPoint(0, 0)

	graph.AddNode(a)
	graph.AddNode(b)
	graph.AddNode(c)
	graph.Connect(a, b)

	graph.Containers = map[*layoutgraph.Node][]*layoutgraph.Node{
		nil: {c},
		c:   {a, b},
	}

	if _, err := NormalizeGaps(ctx, graph); err != nil {
		t.Fatal("failed")
	}

	assert.Equal(t, 100.0, a.TopLeft.X)
	assert.Equal(t, 100.0, a.TopLeft.Y)
	assert.Equal(t, a.TopLeft.X+a.Width+placementcost.IdealGapSize, b.TopLeft.X)

	assert.Equal(t, 0.0, c.TopLeft.X)
	assert.Equal(t, 0.0, c.TopLeft.Y)
	assert.Equal(t, 2000.0, c.Width)
	assert.Equal(t, 3000.0, c.Height)
	assert.True(t, c.Covers(a))
	assert.True(t, c.Covers(b))
}

func TestGapContainerExpansionPushing(t *testing.T) {
	ctx := withTestLogger(context.Background(), t)

	graph := layoutgraph.NewGraph()

	a := layoutgraph.NewNode(1, 10, 10)
	a.TopLeft = geo.NewPoint(100, 100)

	b := layoutgraph.NewNode(2, 30, 30)
	b.TopLeft = geo.NewPoint(90, 90)

	c := layoutgraph.NewNode(3, 10, 10)
	c.TopLeft = geo.NewPoint(130, 90)

	graph.AddNode(a)
	graph.AddNode(b)
	graph.AddNode(c)

	graph.Containers = map[*layoutgraph.Node][]*layoutgraph.Node{
		nil: {b, c},
		b:   {a},
	}

	if _, err := NormalizeGaps(ctx, graph); err != nil {
		t.Fatal("failed")
	}

	if c.TopLeft.X >= b.TopLeft.X && c.TopLeft.X <= (b.TopLeft.X+b.Width) {
		t.Fatalf("node %d at %v overlaps container %d at %v with width %v", c.ID, c.TopLeft, b.ID, b.TopLeft, b.Width)
	}
}

func TestGapNormalizationDoesNotTearLeafContainerViaExternalCycle(t *testing.T) {
	t.Run("vertical_forward_blocks_large_tear", func(t *testing.T) {
		ctx := withTestLogger(context.Background(), t)
		g := layoutgraph.NewGraph()

		// Leaf container holding two disconnected siblings: upper (sib) and lower (anchor).
		// An external cycle anchor -> farBelow -> sideHub -> sib lets farBelow's connected set
		// reach sib from outside. Pulling farBelow upward toward anchor must not drag sib
		// upward away from anchor and tear the leaf container open.
		leafCont := layoutgraph.NewNode(1, 200, 300)
		leafCont.TopLeft = geo.NewPoint(0, 0)
		leafCont.SetContainer(true)
		sib := layoutgraph.NewNode(2, 100, 60)
		sib.TopLeft = geo.NewPoint(50, 60)
		anchor := layoutgraph.NewNode(3, 100, 60)
		anchor.TopLeft = geo.NewPoint(50, 180)

		sideHub := layoutgraph.NewNode(4, 120, 80)
		sideHub.TopLeft = geo.NewPoint(400, 50)
		farBelow := layoutgraph.NewNode(5, 200, 120)
		farBelow.TopLeft = geo.NewPoint(350, 1000)

		g.AddNewNodeToContainer(nil, leafCont)
		g.AddNewNodeToContainer(nil, sideHub)
		g.AddNewNodeToContainer(nil, farBelow)
		g.AddNewNodeToContainer(leafCont, sib)
		g.AddNewNodeToContainer(leafCont, anchor)
		g.Connect(anchor, farBelow)
		g.Connect(sideHub, farBelow)
		g.Connect(sib, sideHub)
		g.ComputeCellSize()

		origSibY, origFarY := sib.TopLeft.Y, farBelow.TopLeft.Y
		txn := mustNewTransaction(t, g, layoutgraph.TransactionOptions{AffectContainers: true})
		moved, _, err := reduceGapToNeighbors(ctx, anchor, txn, gapReductionOptions{
			axis:                   verticalAxis,
			direction:              forwardDirection,
			attemptRecoverSymmetry: false,
		})
		if err != nil {
			t.Fatalf("reduceGapToNeighbors returned unexpected error: %v", err)
		}
		if moved || sib.TopLeft.Y != origSibY || farBelow.TopLeft.Y != origFarY {
			t.Fatalf("expected tearing external cycle move to be rejected; moved=%t sib.Y=%g(want %g) far.Y=%g(want %g)",
				moved, sib.TopLeft.Y, origSibY, farBelow.TopLeft.Y, origFarY)
		}
	})

	t.Run("horizontal_backward_blocks_large_tear", func(t *testing.T) {
		ctx := withTestLogger(context.Background(), t)
		g := layoutgraph.NewGraph()

		// Leaf container on the right with anchor on the left and sib on the right;
		// farLeft is 700px left of leafCont, cycling back to sib via sideHub.
		leafCont := layoutgraph.NewNode(1, 300, 200)
		leafCont.TopLeft = geo.NewPoint(1000, 0)
		leafCont.SetContainer(true)
		anchor := layoutgraph.NewNode(2, 60, 100)
		anchor.TopLeft = geo.NewPoint(1060, 50)
		sib := layoutgraph.NewNode(3, 60, 100)
		sib.TopLeft = geo.NewPoint(1180, 50)

		sideHub := layoutgraph.NewNode(4, 80, 120)
		sideHub.TopLeft = geo.NewPoint(950, 400)
		farLeft := layoutgraph.NewNode(5, 120, 200)
		farLeft.TopLeft = geo.NewPoint(100, 350)

		g.AddNewNodeToContainer(nil, leafCont)
		g.AddNewNodeToContainer(nil, sideHub)
		g.AddNewNodeToContainer(nil, farLeft)
		g.AddNewNodeToContainer(leafCont, anchor)
		g.AddNewNodeToContainer(leafCont, sib)
		g.Connect(anchor, farLeft)
		g.Connect(sideHub, farLeft)
		g.Connect(sib, sideHub)
		g.ComputeCellSize()

		origSibX, origFarX := sib.TopLeft.X, farLeft.TopLeft.X
		txn := mustNewTransaction(t, g, layoutgraph.TransactionOptions{AffectContainers: true})
		moved, _, err := reduceGapToNeighbors(ctx, anchor, txn, gapReductionOptions{
			axis:                   horizontalAxis,
			direction:              backwardDirection,
			attemptRecoverSymmetry: false,
		})
		if err != nil {
			t.Fatalf("reduceGapToNeighbors returned unexpected error: %v", err)
		}
		if moved || sib.TopLeft.X != origSibX || farLeft.TopLeft.X != origFarX {
			t.Fatalf("expected horizontal backward tearing move to be rejected; moved=%t sib.X=%g(want %g) far.X=%g(want %g)",
				moved, sib.TopLeft.X, origSibX, farLeft.TopLeft.X, origFarX)
		}
	})

	t.Run("positive_control_allows_growth_within_cap", func(t *testing.T) {
		ctx := withTestLogger(context.Background(), t)
		g := layoutgraph.NewGraph()

		// External cycle pull is only 200px (<= maxLeafContainerGapGrowth=300),
		// so the leaf-container tear guard must allow it.
		leafCont := layoutgraph.NewNode(1, 200, 300)
		leafCont.TopLeft = geo.NewPoint(0, 0)
		leafCont.SetContainer(true)
		sib := layoutgraph.NewNode(2, 100, 60)
		sib.TopLeft = geo.NewPoint(50, 60)
		anchor := layoutgraph.NewNode(3, 100, 60)
		anchor.TopLeft = geo.NewPoint(50, 180)

		sideHub := layoutgraph.NewNode(4, 120, 80)
		sideHub.TopLeft = geo.NewPoint(400, 50)
		// Gap below leafCont (bottom=300) is 350px; pulling to IdealGapSize=150 moves by -200px (<= 300px).
		below := layoutgraph.NewNode(5, 200, 120)
		below.TopLeft = geo.NewPoint(350, 650)

		g.AddNewNodeToContainer(nil, leafCont)
		g.AddNewNodeToContainer(nil, sideHub)
		g.AddNewNodeToContainer(nil, below)
		g.AddNewNodeToContainer(leafCont, sib)
		g.AddNewNodeToContainer(leafCont, anchor)
		g.Connect(anchor, below)
		g.Connect(sideHub, below)
		g.Connect(sib, sideHub)
		g.ComputeCellSize()

		beforeSpan, _ := containerChildSpan(g, leafCont, false)
		txn := mustNewTransaction(t, g, layoutgraph.TransactionOptions{AffectContainers: true})
		moved, _, err := reduceGapToNeighbors(ctx, anchor, txn, gapReductionOptions{
			axis:                   verticalAxis,
			direction:              forwardDirection,
			attemptRecoverSymmetry: false,
		})
		if err != nil {
			t.Fatalf("reduceGapToNeighbors error: %v", err)
		}
		if !moved {
			t.Fatalf("expected external-cycle pull within cap (200 <= 300) to succeed")
		}
		afterSpan, _ := containerChildSpan(g, leafCont, false)
		if afterSpan > beforeSpan+maxLeafContainerGapGrowth {
			t.Fatalf("positive control grew span beyond cap: %g -> %g", beforeSpan, afterSpan)
		}
	})

	t.Run("nodes_in_between_fallback_allows_shorter_pull", func(t *testing.T) {
		ctx := withTestLogger(context.Background(), t)
		g := layoutgraph.NewGraph()

		// Full pull of farBelow (y=1000) to leafCont (bottom=300, gap=700 -> delta=-550)
		// exceeds maxLeafContainerGapGrowth (300). An intermediate node mid (bottom=650)
		// lies vertically between leafCont and farBelow, giving gap=350 -> delta=-200 (<= 300).
		// Returning ErrInvalidCandidate must allow the nodesInBetween loop to take that shorter pull.
		leafCont := layoutgraph.NewNode(1, 200, 300)
		leafCont.TopLeft = geo.NewPoint(0, 0)
		leafCont.SetContainer(true)
		sib := layoutgraph.NewNode(2, 100, 60)
		sib.TopLeft = geo.NewPoint(50, 60)
		anchor := layoutgraph.NewNode(3, 100, 60)
		anchor.TopLeft = geo.NewPoint(50, 180)

		mid := layoutgraph.NewNode(6, 100, 60)
		mid.TopLeft = geo.NewPoint(220, 590) // horizontally between anchor(50..150) and farBelow(350..550), bottom=650
		sideHub := layoutgraph.NewNode(4, 120, 80)
		sideHub.TopLeft = geo.NewPoint(400, 50)
		farBelow := layoutgraph.NewNode(5, 200, 120)
		farBelow.TopLeft = geo.NewPoint(350, 1000)

		g.AddNewNodeToContainer(nil, leafCont)
		g.AddNewNodeToContainer(nil, mid)
		g.AddNewNodeToContainer(nil, sideHub)
		g.AddNewNodeToContainer(nil, farBelow)
		g.AddNewNodeToContainer(leafCont, sib)
		g.AddNewNodeToContainer(leafCont, anchor)
		g.Connect(anchor, farBelow)
		g.Connect(sideHub, farBelow)
		g.Connect(sib, sideHub)
		g.ComputeCellSize()

		beforeSpan, _ := containerChildSpan(g, leafCont, false)
		txn := mustNewTransaction(t, g, layoutgraph.TransactionOptions{AffectContainers: true})
		moved, _, err := reduceGapToNeighbors(ctx, anchor, txn, gapReductionOptions{
			axis:                   verticalAxis,
			direction:              forwardDirection,
			attemptRecoverSymmetry: false,
		})
		if err != nil {
			t.Fatalf("reduceGapToNeighbors error: %v", err)
		}
		if !moved {
			t.Fatalf("expected nodesInBetween fallback pull (-200 <= 300) to succeed after full pull (-550) was rejected")
		}
		afterSpan, _ := containerChildSpan(g, leafCont, false)
		if afterSpan > beforeSpan+maxLeafContainerGapGrowth {
			t.Fatalf("fallback pull grew leaf container beyond cap: %g -> %g", beforeSpan, afterSpan)
		}
		assert.Equal(t, mid.TopLeft.Y+mid.Height+placementcost.IdealGapSize, farBelow.TopLeft.Y)
	})
}

func TestLeafOnlyExternalContainerSkipsNestedAndSharedContainers(t *testing.T) {
	g := layoutgraph.NewGraph()
	outer := layoutgraph.NewNode(1, 400, 400)
	outer.SetContainer(true)
	inner := layoutgraph.NewNode(2, 200, 200)
	inner.SetContainer(true)
	leaf := layoutgraph.NewNode(3, 80, 40)
	sameSibling := layoutgraph.NewNode(4, 80, 40)
	singleCont := layoutgraph.NewNode(6, 120, 120)
	singleCont.SetContainer(true)
	onlyChild := layoutgraph.NewNode(7, 60, 40)
	outside := layoutgraph.NewNode(5, 80, 40)

	g.AddNewNodeToContainer(nil, outer)
	g.AddNewNodeToContainer(nil, singleCont)
	g.AddNewNodeToContainer(nil, outside)
	g.AddNewNodeToContainer(outer, inner)
	g.AddNewNodeToContainer(inner, leaf)
	g.AddNewNodeToContainer(inner, sameSibling)
	g.AddNewNodeToContainer(singleCont, onlyChild)

	if got := leafOnlyExternalContainer(leaf, outside); got != inner {
		t.Fatalf("expected leaf-only container inner, got %v", got)
	}
	if got := leafOnlyExternalContainer(leaf, sameSibling); got != nil {
		t.Fatalf("expected nil when nearestAhead is inside same container, got %v", got)
	}
	if got := leafOnlyExternalContainer(inner, outside); got != nil {
		t.Fatalf("expected nil for outer container that holds nested containers, got %v", got)
	}
	if got := leafOnlyExternalContainer(onlyChild, outside); got != nil {
		t.Fatalf("expected nil for single-child container, got %v", got)
	}

	// Active cluster inside outer containing a nested container must also disqualify outer.
	gClust := layoutgraph.NewGraph()
	cOuter := layoutgraph.NewNode(10, 500, 500)
	cOuter.TopLeft = geo.NewPoint(0, 0)
	cOuter.SetContainer(true)
	cNested := layoutgraph.NewNode(11, 150, 150)
	cNested.TopLeft = geo.NewPoint(40, 40)
	cNested.SetContainer(true)
	cPeer := layoutgraph.NewNode(12, 80, 40)
	cPeer.TopLeft = geo.NewPoint(220, 40)
	cLeaf := layoutgraph.NewNode(13, 80, 40)
	cLeaf.TopLeft = geo.NewPoint(40, 260)
	cOut := layoutgraph.NewNode(14, 80, 40)
	cOut.TopLeft = geo.NewPoint(600, 260)
	gClust.AddNewNodeToContainer(nil, cOuter)
	gClust.AddNewNodeToContainer(nil, cOut)
	gClust.AddNewNodeToContainer(cOuter, cNested)
	gClust.AddNewNodeToContainer(cOuter, cPeer)
	gClust.AddNewNodeToContainer(cOuter, cLeaf)

	cluster := &layoutgraph.Cluster{
		Nodes:              []*layoutgraph.Node{cNested, cPeer},
		Graph:              gClust,
		Container:          cOuter,
		Arrangement:        layoutgraph.Row,
		DesiredArrangement: layoutgraph.Row,
	}
	cluster.Vessel = grouping.CreateVessel(cluster, 15)
	cluster.Vessel.TopLeft = geo.NewPoint(40, 40)
	grouping.AddCluster(gClust, cluster)

	if got := leafOnlyExternalContainer(cLeaf, cOut); got != nil {
		t.Fatalf("expected nil for container holding active cluster with nested container, got %v", got)
	}
}

// TODO: add bidirectional gap-normalization coverage proving both outer nodes
// move toward a connected center node.

func TestGapNormalizationCrossContainerPerpGap(t *testing.T) {
	t.Run("diagonal_narrow_corridor_blocks_container_slide", func(t *testing.T) {
		ctx := withTestLogger(context.Background(), t)
		g := layoutgraph.NewGraph()

		outer := layoutgraph.NewNode(1, 700, 1000)
		outer.TopLeft = geo.NewPoint(0, 0)
		outer.SetContainer(true)

		// cA sits diagonally above-left of cB with perpGap = 27 (< ConnectedNodeGap=60)
		// and vertical gap = 250 (> largeGapThreshold). Sliding cA downward toward
		// outer's bottom wall must be blocked so cA does not squeeze 27px beside cB.
		cA := layoutgraph.NewNode(2, 252, 186)
		cA.TopLeft = geo.NewPoint(60, 60)
		cA.SetContainer(true)
		cB := layoutgraph.NewNode(3, 259, 400)
		cB.TopLeft = geo.NewPoint(339, 496)
		cB.SetContainer(true)

		leafA := layoutgraph.NewNode(4, 132, 66)
		leafA.TopLeft = geo.NewPoint(120, 120)
		leafB := layoutgraph.NewNode(5, 139, 280)
		leafB.TopLeft = geo.NewPoint(399, 556)

		g.AddNewNodeToContainer(nil, outer)
		g.AddNewNodeToContainer(outer, cA)
		g.AddNewNodeToContainer(outer, cB)
		g.AddNewNodeToContainer(cA, leafA)
		g.AddNewNodeToContainer(cB, leafB)
		g.Connect(leafA, leafB)

		origCAY := cA.TopLeft.Y
		txn := mustNewTransaction(t, g, layoutgraph.TransactionOptions{AffectContainers: true})
		_, err := gapNormalization(ctx, layoutgraph.Nodes{leafA}, txn, g, gapNormalizationOptions{
			axis:      verticalAxis,
			direction: forwardDirection,
		})
		if err != nil {
			t.Fatalf("gapNormalization error: %v", err)
		}
		if cA.TopLeft.Y != origCAY {
			t.Fatalf("expected diagonal sibling container cA (perpGap=27) not to slide down, moved from %g to %g", origCAY, cA.TopLeft.Y)
		}
	})

	t.Run("aligned_containers_still_slide_via_least_distance_fallback", func(t *testing.T) {
		ctx := withTestLogger(context.Background(), t)
		g := layoutgraph.NewGraph()

		outer := layoutgraph.NewNode(1, 500, 1100)
		outer.TopLeft = geo.NewPoint(0, 0)
		outer.SetContainer(true)

		// cA sits directly above cB (perpGap == 0) with a large 400px vertical gap.
		// Moving cA to outer's bottom wall collides with cB, so the leastDistance
		// fallback must still slide cA down to cB.Top - IdealGapSize.
		cA := layoutgraph.NewNode(2, 220, 180)
		cA.TopLeft = geo.NewPoint(100, 60)
		cA.SetContainer(true)
		cB := layoutgraph.NewNode(3, 220, 240)
		cB.TopLeft = geo.NewPoint(100, 640)
		cB.SetContainer(true)

		leafA := layoutgraph.NewNode(4, 100, 60)
		leafA.TopLeft = geo.NewPoint(160, 120)
		leafB := layoutgraph.NewNode(5, 100, 120)
		leafB.TopLeft = geo.NewPoint(160, 700)

		g.AddNewNodeToContainer(nil, outer)
		g.AddNewNodeToContainer(outer, cA)
		g.AddNewNodeToContainer(outer, cB)
		g.AddNewNodeToContainer(cA, leafA)
		g.AddNewNodeToContainer(cB, leafB)
		g.Connect(leafA, leafB)

		origGap := cB.TopLeft.Y - (cA.TopLeft.Y + cA.Height)
		txn := mustNewTransaction(t, g, layoutgraph.TransactionOptions{AffectContainers: true})
		_, err := gapNormalization(ctx, layoutgraph.Nodes{leafA}, txn, g, gapNormalizationOptions{
			axis:      verticalAxis,
			direction: forwardDirection,
		})
		if err != nil {
			t.Fatalf("gapNormalization error: %v", err)
		}
		afterGap := cB.TopLeft.Y - (cA.TopLeft.Y + cA.Height)
		if afterGap >= origGap {
			t.Fatalf("expected aligned sibling containers (perpGap=0) to close gap, remained %g -> %g", origGap, afterGap)
		}
		assert.Equal(t, placementcost.IdealGapSize, afterGap)
	})
}
