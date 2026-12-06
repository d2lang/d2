package trees

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestPlaceWithObstaclesAvoidsBottomBlocker(t *testing.T) {
	t.Parallel()

	build := func(obstacles []geo.Box) (height float64, orient geo.Orientation) {
		g := layoutgraph.NewGraph()
		// Build a 3-node triangle (root-p1-p2) so root is a non-fixed terminal
		// (fixedOrigin == nil) with a branching tree root -> a -> {b, c} attached.
		root := layoutgraph.NewNode(1, 60, 40)
		root.TopLeft = geo.NewPoint(0, 0)
		p1 := layoutgraph.NewNode(5, 60, 40)
		p1.TopLeft = geo.NewPoint(120, 0)
		p2 := layoutgraph.NewNode(6, 60, 40)
		p2.TopLeft = geo.NewPoint(240, 0)
		a := layoutgraph.NewNode(2, 60, 40)
		b := layoutgraph.NewNode(3, 60, 40)
		c := layoutgraph.NewNode(4, 60, 40)
		for _, n := range []*layoutgraph.Node{root, p1, p2, a, b, c} {
			g.AddNewNodeToContainer(nil, n)
		}
		g.Connect(root, p1)
		g.Connect(p1, p2)
		g.Connect(p2, root)
		g.Connect(root, a)
		g.Connect(a, b)
		g.Connect(a, c)

		require.NoError(t, Preprocess(context.Background(), g))
		require.NotEmpty(t, g.Trees[root], "expected branching tree to be extracted under root")
		require.NoError(t, PlaceWithObstacles(context.Background(), g, nil, obstacles))

		tl, br := g.BoundingBox()
		require.NotNil(t, tl)
		require.NotNil(t, br)
		return br.Y - tl.Y, g.Trees[root][0].Orientation
	}

	// Control: without obstacles, the tree attaches vertically (Bottom).
	controlH, controlOrient := build(nil)
	assert.Equal(t, geo.Bottom, controlOrient)
	assert.Greater(t, controlH, 160.0)

	// Fix: a bottom obstacle blocking normalized height > 160 must reject BOTH
	// Bottom AND Top (since Top has the same normalized height after FitToGraph)
	// and orient the tree horizontally (Left or Right) so height <= 160.
	bottomBlocker := []geo.Box{{TopLeft: geo.NewPoint(-1e6, 160), Width: 2e6, Height: 1e6}}
	fixedH, fixedOrient := build(bottomBlocker)
	assert.True(t, fixedOrient.IsHorizontal(), "expected horizontal tree orientation to avoid bottom blocker, got %v", fixedOrient)
	assert.LessOrEqual(t, fixedH, 160.0)
}

func TestPlaceWithObstaclesFixedOriginValidityAndProjection(t *testing.T) {
	t.Parallel()

	// 1. Validity precedence: when a fixed root sits at (100,100) inside a fixed
	// container with fixedOrigin=(0,0), Bottom and Right stay inside [0,inf)x[0,inf)
	// (valid finite distance) while Top and Left spill past fixedOrigin (< 0,
	// returning distance == +Inf). When BOTH Bottom and Right are blocked by
	// obstacles, invalid Top/Left orientations must NEVER beat a valid finite
	// orientation even though their negative-coordinate bounds have 0 overlaps.
	g1 := layoutgraph.NewGraph()
	c1 := layoutgraph.NewNode(10, 400, 400)
	c1.SetContainer(true)
	c1.FixedTopLeft = geo.NewPoint(0, 0)
	root1 := layoutgraph.NewNode(1, 60, 40)
	root1.TopLeft = geo.NewPoint(100, 100)
	root1.FixedTopLeft = geo.NewPoint(100, 100)
	a1 := layoutgraph.NewNode(2, 60, 40)
	b1 := layoutgraph.NewNode(3, 60, 40)
	c1Leaf := layoutgraph.NewNode(4, 60, 40)
	for _, n := range []*layoutgraph.Node{root1, a1, b1, c1Leaf} {
		g1.AddNewNodeToContainer(nil, n)
	}
	g1.Connect(root1, a1)
	g1.Connect(a1, b1)
	g1.Connect(a1, c1Leaf)

	require.NoError(t, Preprocess(context.Background(), g1))
	require.NotEmpty(t, g1.Trees[root1])
	// Mirror node_placement's per-container subgraph layout: child nodes carry
	// Container=c1 while c1 itself lives in the parent graph.
	for _, n := range []*layoutgraph.Node{root1, a1, b1, c1Leaf} {
		n.Container = c1
	}
	g1.Containers[c1] = g1.Containers[nil]
	delete(g1.Containers, nil)

	bothBlocked := []geo.Box{
		{TopLeft: geo.NewPoint(-1e6, 240), Width: 2e6, Height: 1e6},
		{TopLeft: geo.NewPoint(240, -1e6), Width: 1e6, Height: 2e6},
	}
	require.NoError(t, PlaceWithObstacles(context.Background(), g1, c1, bothBlocked))
	tl1, _ := g1.BoundingBox()
	require.NotNil(t, tl1)
	assert.GreaterOrEqual(t, tl1.X, 0.0, "invalid +Inf Left orientation must not escape fixedOrigin.X")
	assert.GreaterOrEqual(t, tl1.Y, 0.0, "invalid +Inf Top orientation must not escape fixedOrigin.Y")
	assert.True(t, g1.Trees[root1][0].Orientation == geo.Bottom || g1.Trees[root1][0].Orientation == geo.Right)

	// 2. Non-zero fixedOrigin frame projection: root sits at raw (600, 500) with
	// FixedTopLeft=(100, 100), so fixedOrigin=(500, 400). A container-local bottom
	// obstacle at y>=240 (meaning raw y>=640) must be projected relative to
	// fixedOrigin so Bottom is rejected and Right is selected (whereas raw y=500
	// without subtracting fixedOrigin would falsely hit y>=240 in all orientations).
	g2 := layoutgraph.NewGraph()
	c2 := layoutgraph.NewNode(20, 400, 400)
	c2.SetContainer(true)
	c2.FixedTopLeft = geo.NewPoint(500, 400)
	root2 := layoutgraph.NewNode(1, 60, 40)
	root2.TopLeft = geo.NewPoint(600, 500)
	root2.FixedTopLeft = geo.NewPoint(100, 100)
	a2 := layoutgraph.NewNode(2, 60, 40)
	b2 := layoutgraph.NewNode(3, 60, 40)
	c2Leaf := layoutgraph.NewNode(4, 60, 40)
	for _, n := range []*layoutgraph.Node{root2, a2, b2, c2Leaf} {
		g2.AddNewNodeToContainer(nil, n)
	}
	g2.Connect(root2, a2)
	g2.Connect(a2, b2)
	g2.Connect(a2, c2Leaf)

	require.NoError(t, Preprocess(context.Background(), g2))
	require.NotEmpty(t, g2.Trees[root2])
	for _, n := range []*layoutgraph.Node{root2, a2, b2, c2Leaf} {
		n.Container = c2
	}
	g2.Containers[c2] = g2.Containers[nil]
	delete(g2.Containers, nil)

	localBottomBlocker := []geo.Box{{TopLeft: geo.NewPoint(-1e6, 240), Width: 2e6, Height: 1e6}}
	require.NoError(t, PlaceWithObstacles(context.Background(), g2, c2, localBottomBlocker))
	tl2, br2 := g2.BoundingBox()
	require.NotNil(t, tl2)
	require.NotNil(t, br2)
	assert.Equal(t, geo.Right, g2.Trees[root2][0].Orientation, "expected Right orientation after subtracting non-zero fixedOrigin=(500,400)")
	assert.LessOrEqual(t, br2.Y-400, 240.0)
}
