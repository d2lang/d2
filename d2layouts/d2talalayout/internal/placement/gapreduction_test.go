package placement

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/d2lang/d2/lib/geo"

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
