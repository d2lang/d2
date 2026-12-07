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

	// Container with explicit direction: right (must not flip X internally),
	// containing a nested direction: down container (must protect both X and Y).
	rightBox := layoutgraph.NewNode(2, 340, 260)
	rightBox.SetContainer(true)
	rightBox.TopLeft = geo.NewPoint(120, 0)
	g.AddNewNodeToContainer(nil, rightBox)
	g.Directions[rightBox] = geo.Right
	rLeft := layoutgraph.NewNode(3, 60, 40)
	rLeft.TopLeft = geo.NewPoint(140, 40)
	rRight := layoutgraph.NewNode(4, 140, 180)
	rRight.SetContainer(true)
	rRight.TopLeft = geo.NewPoint(280, 40)
	g.AddNewNodeToContainer(rightBox, rLeft)
	g.AddNewNodeToContainer(rightBox, rRight)
	g.Directions[rRight] = geo.Bottom
	nestedTop := layoutgraph.NewNode(20, 60, 40)
	nestedTop.TopLeft = geo.NewPoint(320, 60)
	nestedBot := layoutgraph.NewNode(21, 60, 40)
	nestedBot.TopLeft = geo.NewPoint(320, 160)
	g.AddNewNodeToContainer(rRight, nestedTop)
	g.AddNewNodeToContainer(rRight, nestedBot)
	g.Connect(nestedTop, nestedBot)
	g.Connect(rLeft, rRight)
	g.Connect(outer, rightBox)

	// Container with explicit direction: down (must not flip Y internally).
	downBox := layoutgraph.NewNode(5, 140, 240)
	downBox.SetContainer(true)
	downBox.TopLeft = geo.NewPoint(120, 300)
	g.AddNewNodeToContainer(nil, downBox)
	g.Directions[downBox] = geo.Bottom
	dTop := layoutgraph.NewNode(6, 60, 40)
	dTop.TopLeft = geo.NewPoint(160, 320)
	dBot := layoutgraph.NewNode(7, 60, 40)
	dBot.TopLeft = geo.NewPoint(160, 460)
	g.AddNewNodeToContainer(downBox, dTop)
	g.AddNewNodeToContainer(downBox, dBot)
	g.Connect(dTop, dBot)
	g.Connect(outer, downBox)

	// Active sequence (matches PreprocessSequences representation: vessel in
	// g.Nodes, steps removed from g.Nodes with step.Sequence = seq).
	seqStep1 := layoutgraph.NewNode(30, 240, 160)
	seqStep1.SetContainer(true)
	seqStep1.TopLeft = geo.NewPoint(520, 300)
	g.AddNewNodeToContainer(nil, seqStep1)
	seqChildL := layoutgraph.NewNode(31, 40, 30)
	seqChildL.TopLeft = geo.NewPoint(580, 360)
	seqChildR := layoutgraph.NewNode(32, 40, 30)
	seqChildR.TopLeft = geo.NewPoint(650, 360)
	g.AddNewNodeToContainer(seqStep1, seqChildL)
	g.AddNewNodeToContainer(seqStep1, seqChildR)
	g.Connect(seqChildL, seqChildR)

	seqStep2 := layoutgraph.NewNode(33, 80, 60)
	seqStep2.TopLeft = geo.NewPoint(520+layoutgraph.SequenceAdvance(seqStep1.Width), 300)
	g.AddNewNodeToContainer(nil, seqStep2)

	seqVessel := layoutgraph.NewNode(34, 0, 0)
	seq := &layoutgraph.Sequence{
		Vessel: seqVessel,
		Nodes:  []*layoutgraph.Node{seqStep1, seqStep2},
		Graph:  g,
	}
	seq.SyncGeometry()
	seq.PlaceVessel()
	g.AddNewNodeToContainer(nil, seqVessel)
	for _, step := range seq.Nodes {
		step.Sequence = seq
		g.RemoveNode(step)
		step.Container = nil
	}
	var rootChildren []*layoutgraph.Node
	for _, child := range g.Containers[nil] {
		if child.Sequence != seq {
			rootChildren = append(rootChildren, child)
		}
	}
	g.Containers[nil] = rootChildren
	g.Sequences[seqVessel] = seq
	g.Connect(outer, seqVessel)

	// Undirected control container (must still mirror both X and Y normally).
	freeBox := layoutgraph.NewNode(8, 260, 240)
	freeBox.SetContainer(true)
	freeBox.TopLeft = geo.NewPoint(520, 0)
	g.AddNewNodeToContainer(nil, freeBox)
	fA := layoutgraph.NewNode(9, 60, 40)
	fA.TopLeft = geo.NewPoint(540, 20)
	fB := layoutgraph.NewNode(10, 60, 40)
	fB.TopLeft = geo.NewPoint(680, 160)
	g.AddNewNodeToContainer(freeBox, fA)
	g.AddNewNodeToContainer(freeBox, fB)
	g.Connect(fA, fB)
	g.Connect(outer, freeBox)

	require.NoError(t, mirrorAxesInContainer(context.Background(), g, nil, true, true))

	// Outer blocks mirrored along both X and Y.
	assert.Less(t, rightBox.TopLeft.X, outer.TopLeft.X, "expected outer blocks to mirror X")
	assert.Less(t, downBox.TopLeft.Y, rightBox.TopLeft.Y, "expected outer blocks to mirror Y")
	assert.Less(t, seqVessel.TopLeft.X, outer.TopLeft.X, "expected sequence vessel block to mirror X")

	// Protected descendant containers kept their explicit internal flow direction.
	assert.Less(t, rLeft.TopLeft.X, rRight.TopLeft.X, "direction: right descendant must not invert X")
	assert.Less(t, nestedTop.TopLeft.Y, nestedBot.TopLeft.Y, "nested direction: down inside direction: right must not invert Y")
	assert.Less(t, dTop.TopLeft.Y, dBot.TopLeft.Y, "direction: down descendant must not invert Y")

	// Active sequence steps stayed left-to-right and moved cleanly with the mirrored vessel.
	assert.InDelta(t, seqVessel.TopLeft.X, seqStep1.TopLeft.X, 1e-6, "first sequence step must align with mirrored vessel X")
	assert.InDelta(t, seqVessel.TopLeft.Y, seqStep1.TopLeft.Y, 1e-6, "first sequence step must align with mirrored vessel Y")
	assert.InDelta(t, seqVessel.TopLeft.X+layoutgraph.SequenceAdvance(seqStep1.Width), seqStep2.TopLeft.X, 1e-6, "sequence steps must remain ordered left-to-right inside mirrored vessel")
	assert.Less(t, seqChildL.TopLeft.X, seqChildR.TopLeft.X, "children inside a container sequence step must not flip X")
	assert.GreaterOrEqual(t, seqChildL.TopLeft.X, seqStep1.TopLeft.X, "container step children must translate rigidly with step")
	assert.LessOrEqual(t, seqChildR.TopLeft.X+seqChildR.Width, seqStep1.TopLeft.X+seqStep1.Width, "container step children must remain inside step bounds")

	// Undirected control container still mirrored both X and Y.
	assert.Greater(t, fA.TopLeft.X, fB.TopLeft.X, "undirected descendant should mirror X")
	assert.Greater(t, fA.TopLeft.Y, fB.TopLeft.Y, "undirected descendant should mirror Y")
}

func TestMirrorAxesInNonNilRootContainerAllowsRootToMirror(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	root := layoutgraph.NewNode(1, 300, 120)
	root.SetContainer(true)
	root.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(nil, root)
	g.Directions[root] = geo.Right

	a := layoutgraph.NewNode(2, 60, 40)
	a.TopLeft = geo.NewPoint(40, 40)
	b := layoutgraph.NewNode(3, 60, 40)
	b.TopLeft = geo.NewPoint(180, 40)
	g.AddNewNodeToContainer(root, a)
	g.AddNewNodeToContainer(root, b)
	g.Connect(a, b)

	// When root itself is the target container being oriented, its own direct
	// children must still mirror rather than self-protecting.
	require.NoError(t, mirrorAxesInContainer(context.Background(), g, root, true, false))
	assert.Greater(t, a.TopLeft.X, b.TopLeft.X, "rootContainer's own children must mirror when orienting rootContainer")
}

func TestContainerEdgeDirectionsCountsDescendantHierarchyEdges(t *testing.T) {
	t.Parallel()

	t.Run("full graph", func(t *testing.T) {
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
	})

	t.Run("component subgraph with descendants only in Containers map", func(t *testing.T) {
		t.Parallel()

		parent := layoutgraph.NewGraph()
		outer := layoutgraph.NewNode(10, 500, 500)
		outer.SetContainer(true)
		outer.TopLeft = geo.NewPoint(0, 0)
		parent.AddNewNodeToContainer(nil, outer)

		pc := layoutgraph.NewNode(1, 60, 40)
		pc.TopLeft = geo.NewPoint(40, 320)
		parent.AddNewNodeToContainer(outer, pc)

		aws := layoutgraph.NewNode(2, 240, 400)
		aws.SetContainer(true)
		aws.TopLeft = geo.NewPoint(160, 40)
		parent.AddNewNodeToContainer(outer, aws)

		h := layoutgraph.NewHierarchy()
		a := layoutgraph.NewNode(3, 60, 40)
		a.TopLeft = geo.NewPoint(200, 80)
		b := layoutgraph.NewNode(4, 60, 40)
		b.TopLeft = geo.NewPoint(200, 200)
		c := layoutgraph.NewNode(5, 60, 40)
		c.TopLeft = geo.NewPoint(200, 320)
		for i, n := range []*layoutgraph.Node{a, b, c} {
			parent.AddNewNodeToContainer(aws, n)
			n.Hierarchy = h
			h.Levels()[n] = i
		}
		e1 := parent.Connect(a, b)
		e1.TargetArrowhead = layoutgraph.TriangleArrowhead
		e2 := parent.Connect(b, c)
		e2.TargetArrowhead = layoutgraph.TriangleArrowhead
		e3 := parent.Connect(pc, aws)
		e3.TargetArrowhead = layoutgraph.TriangleArrowhead

		// Build a node_placement-style component subgraph whose sg.Nodes holds only
		// direct children of outer ([pc, aws]), while descendants live in sg.Containers.
		sg := layoutgraph.NewGraph()
		sg.CopyEntitiesFrom(parent)
		sg.Nodes = []*layoutgraph.Node{pc, aws}
		pc.Graph = sg
		aws.Graph = sg

		counts, _ := containerEdgeDirections(sg, outer, nil)
		assert.Equal(t, 2, counts.bottom, "component subgraph must still see descendant hierarchy votes via Containers map")
		tr := counts.transformsTo(geo.NONE)
		assert.False(t, tr.mirrorY, "component subgraph direct() must not flip downward nested hierarchy")
	})

	t.Run("explicit direction descendant does not vote on protected axes", func(t *testing.T) {
		t.Parallel()

		g := layoutgraph.NewGraph()
		// Regular downward outer edge x -> y.
		x := layoutgraph.NewNode(1, 60, 40)
		x.TopLeft = geo.NewPoint(0, 0)
		y := layoutgraph.NewNode(2, 60, 40)
		y.TopLeft = geo.NewPoint(0, 120)
		g.AddNewNodeToContainer(nil, x)
		g.AddNewNodeToContainer(nil, y)
		exy := g.Connect(x, y)
		exy.TargetArrowhead = layoutgraph.TriangleArrowhead

		// Explicit direction: up container with a 3-node upward hierarchy a -> b -> c.
		upBox := layoutgraph.NewNode(3, 180, 320)
		upBox.SetContainer(true)
		upBox.TopLeft = geo.NewPoint(160, 0)
		g.AddNewNodeToContainer(nil, upBox)
		g.Directions[upBox] = geo.Top

		hUp := layoutgraph.NewHierarchy()
		a := layoutgraph.NewNode(4, 60, 40)
		a.TopLeft = geo.NewPoint(200, 260)
		b := layoutgraph.NewNode(5, 60, 40)
		b.TopLeft = geo.NewPoint(200, 150)
		c := layoutgraph.NewNode(6, 60, 40)
		c.TopLeft = geo.NewPoint(200, 40)
		for i, n := range []*layoutgraph.Node{a, b, c} {
			g.AddNewNodeToContainer(upBox, n)
			n.Hierarchy = hUp
			hUp.Levels()[n] = i
		}
		e1 := g.Connect(a, b)
		e1.TargetArrowhead = layoutgraph.TriangleArrowhead
		e2 := g.Connect(b, c)
		e2.TargetArrowhead = layoutgraph.TriangleArrowhead

		// Explicit direction: left container with a 3-node leftward hierarchy l1 -> l2 -> l3.
		leftBox := layoutgraph.NewNode(7, 320, 120)
		leftBox.SetContainer(true)
		leftBox.TopLeft = geo.NewPoint(400, 0)
		g.AddNewNodeToContainer(nil, leftBox)
		g.Directions[leftBox] = geo.Left

		hLeft := layoutgraph.NewHierarchy()
		l1 := layoutgraph.NewNode(8, 60, 40)
		l1.TopLeft = geo.NewPoint(640, 40)
		l2 := layoutgraph.NewNode(9, 60, 40)
		l2.TopLeft = geo.NewPoint(530, 40)
		l3 := layoutgraph.NewNode(10, 60, 40)
		l3.TopLeft = geo.NewPoint(420, 40)
		for i, n := range []*layoutgraph.Node{l1, l2, l3} {
			g.AddNewNodeToContainer(leftBox, n)
			n.Hierarchy = hLeft
			hLeft.Levels()[n] = i
		}
		e3 := g.Connect(l1, l2)
		e3.TargetArrowhead = layoutgraph.TriangleArrowhead
		e4 := g.Connect(l2, l3)
		e4.TargetArrowhead = layoutgraph.TriangleArrowhead

		counts, _ := containerEdgeDirections(g, nil, nil)
		assert.Equal(t, 1, counts.bottom, "outer downward edge x -> y must drive vertical orientation")
		assert.Equal(t, 0, counts.top, "explicit direction: up descendant must not vote on protected Y axis")
		assert.Equal(t, 0, counts.left, "explicit direction: left descendant must not vote on protected X axis")
		tr := counts.transformsTo(geo.NONE)
		assert.False(t, tr.mirrorY, "protected direction: up container must not flip outer downward edges")
		assert.False(t, tr.mirrorX, "protected direction: left container must not flip outer horizontal edges")
	})
}
