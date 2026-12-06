package placement

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestMirrorAxesProtectsExplicitDirectionAndSequenceDescendants(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	outer := layoutgraph.NewNode(1, 60, 40)
	outer.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(nil, outer)

	// Container with explicit direction: right (must not flip X internally).
	rightBox := layoutgraph.NewNode(2, 260, 120)
	rightBox.SetContainer(true)
	rightBox.TopLeft = geo.NewPoint(120, 0)
	g.AddNewNodeToContainer(nil, rightBox)
	g.Directions[rightBox] = geo.Right
	rLeft := layoutgraph.NewNode(3, 60, 40)
	rLeft.TopLeft = geo.NewPoint(140, 40)
	rRight := layoutgraph.NewNode(4, 60, 40)
	rRight.TopLeft = geo.NewPoint(280, 40)
	g.AddNewNodeToContainer(rightBox, rLeft)
	g.AddNewNodeToContainer(rightBox, rRight)
	g.Connect(rLeft, rRight)
	g.Connect(outer, rightBox)

	// Container with explicit direction: down (must not flip Y internally).
	downBox := layoutgraph.NewNode(5, 140, 240)
	downBox.SetContainer(true)
	downBox.TopLeft = geo.NewPoint(120, 200)
	g.AddNewNodeToContainer(nil, downBox)
	g.Directions[downBox] = geo.Bottom
	dTop := layoutgraph.NewNode(6, 60, 40)
	dTop.TopLeft = geo.NewPoint(160, 220)
	dBot := layoutgraph.NewNode(7, 60, 40)
	dBot.TopLeft = geo.NewPoint(160, 360)
	g.AddNewNodeToContainer(downBox, dTop)
	g.AddNewNodeToContainer(downBox, dBot)
	g.Connect(dTop, dBot)
	g.Connect(outer, downBox)

	// Undirected control container (must still mirror both X and Y normally).
	freeBox := layoutgraph.NewNode(8, 260, 240)
	freeBox.SetContainer(true)
	freeBox.TopLeft = geo.NewPoint(440, 0)
	g.AddNewNodeToContainer(nil, freeBox)
	fA := layoutgraph.NewNode(9, 60, 40)
	fA.TopLeft = geo.NewPoint(460, 20)
	fB := layoutgraph.NewNode(10, 60, 40)
	fB.TopLeft = geo.NewPoint(600, 160)
	g.AddNewNodeToContainer(freeBox, fA)
	g.AddNewNodeToContainer(freeBox, fB)
	g.Connect(fA, fB)
	g.Connect(outer, freeBox)

	require.NoError(t, mirrorAxesInContainer(context.Background(), g, nil, true, true))

	// Outer blocks mirrored along both X and Y.
	assert.Less(t, rightBox.TopLeft.X, outer.TopLeft.X, "expected outer blocks to mirror X")
	assert.Less(t, downBox.TopLeft.Y, rightBox.TopLeft.Y, "expected outer blocks to mirror Y")

	// Protected descendant containers kept their explicit internal flow direction.
	assert.Less(t, rLeft.TopLeft.X, rRight.TopLeft.X, "direction: right descendant must not invert X")
	assert.Less(t, dTop.TopLeft.Y, dBot.TopLeft.Y, "direction: down descendant must not invert Y")

	// Undirected control container still mirrored both X and Y.
	assert.Greater(t, fA.TopLeft.X, fB.TopLeft.X, "undirected descendant should mirror X")
	assert.Greater(t, fA.TopLeft.Y, fB.TopLeft.Y, "undirected descendant should mirror Y")
}

func TestContainerEdgeDirectionsCountsDescendantHierarchyEdges(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	pc := layoutgraph.NewNode(1, 60, 40)
	pc.TopLeft = geo.NewPoint(0, 300)
	g.AddNewNodeToContainer(nil, pc)

	aws := layoutgraph.NewNode(2, 240, 400)
	aws.SetContainer(true)
	aws.TopLeft = geo.NewPoint(140, 0)
	g.AddNewNodeToContainer(nil, aws)

	h := layoutgraph.NewHierarchy()
	a := layoutgraph.NewNode(3, 60, 40)
	a.TopLeft = geo.NewPoint(200, 40)
	b := layoutgraph.NewNode(4, 60, 40)
	b.TopLeft = geo.NewPoint(200, 160)
	c := layoutgraph.NewNode(5, 60, 40)
	c.TopLeft = geo.NewPoint(200, 280)
	for i, n := range []*layoutgraph.Node{a, b, c} {
		g.AddNewNodeToContainer(aws, n)
		n.Hierarchy = h
		h.Levels()[n] = i
	}
	// 2 downward internal hierarchy edges inside aws vs 1 upward cross-container edge pc -> a.
	e1 := g.Connect(a, b)
	e1.TargetArrowhead = layoutgraph.TriangleArrowhead
	e2 := g.Connect(b, c)
	e2.TargetArrowhead = layoutgraph.TriangleArrowhead
	e3 := g.Connect(pc, a)
	e3.TargetArrowhead = layoutgraph.TriangleArrowhead

	counts, _ := containerEdgeDirections(g, nil, nil)
	assert.Equal(t, 2, counts.bottom, "expected internal downward hierarchy edges to count toward bottom")
	assert.Equal(t, 1, counts.top, "expected upward cross-boundary edge pc -> a to count toward top")
	tr := counts.transformsTo(geo.NONE)
	assert.False(t, tr.mirrorY, "outer undirected direct() must not flip a downward nested hierarchy upside-down")
}
