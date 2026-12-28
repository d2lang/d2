package routing

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestTunnelSimple(t *testing.T) {
	g := layoutgraph.NewGraph()

	a := layoutgraph.NewNode(0, 100, 100)
	b := layoutgraph.NewNode(1, 100, 100)

	a.TopLeft = geo.NewPoint(0, 0)
	b.TopLeft = geo.NewPoint(300, 0)

	g.AddNodeUnchecked(a)
	g.AddNodeUnchecked(b)

	g.Connect(a, b)

	{
		tunnels := buildTunnelsForTest(t, g)
		assert.Equal(t, 1, len(tunnels))
		for _, entry := range []*TunnelEntry{tunnels[0].EntryA, tunnels[0].EntryB} {
			metadata, ok := entry.OVGNode.portMetadataFor(entry.Node)
			assert.True(t, ok)
			assert.Zero(t, metadata.directions)
			assert.False(t, metadata.isCenterPort)
		}
	}

	b.TopLeft.Y = 300

	{
		tunnels := buildTunnelsForTest(t, g)
		assert.Equal(t, 0, len(tunnels))
	}
}

func TestTunnelObscured(t *testing.T) {
	g := layoutgraph.NewGraph()

	a := layoutgraph.NewNode(0, 100, 100)
	b := layoutgraph.NewNode(1, 100, 100)

	a.TopLeft = geo.NewPoint(0, 0)
	b.TopLeft = geo.NewPoint(500, 0)

	g.AddNodeUnchecked(a)
	g.AddNodeUnchecked(b)
	g.Connect(a, b)

	// Fully obscured
	c := layoutgraph.NewNode(2, 100, 100)
	c.TopLeft = geo.NewPoint(300, 0)
	g.AddNodeUnchecked(c)

	{
		tunnels := buildTunnelsForTest(t, g)
		assert.Equal(t, 0, len(tunnels))
	}

	// Partially obscured at end, and not enough room for a tunnel
	// ┌─────┐                ┌──────┐
	// │     │        ┌─────┐ │      │
	// │     │        │     │ │      │
	// │ a   │        │     │ │  b   │
	// │     │        │ c   │ │      │
	// │     │        │     │ │      │
	// └─────┘        └─────┘ └──────┘
	c.TopLeft = geo.NewPoint(300, 1)
	{
		tunnels := buildTunnelsForTest(t, g)
		assert.Equal(t, 0, len(tunnels))
	}

	// Partially obscured at end, and enough room for a tunnel
	// ┌─────┐                ┌──────┐
	// │     │--------------> │      │
	// │     │                │      │
	// │ a   │        ┌─────┐ │  b   │
	// │     │        │ c   │ │      │
	// │     │        │     │ │      │
	// └─────┘        └─────┘ └──────┘
	c.TopLeft = geo.NewPoint(300, segmentSpacingBuffer+1)
	{
		tunnels := buildTunnelsForTest(t, g)
		assert.Equal(t, 1, len(tunnels))
	}

	// Partially obscured at start, and enough room for a tunnel
	//              ┌─────┐
	// ┌─────┐      │ c   │   ┌──────┐
	// │     │      │     │   │      │
	// │     │      └─────┘   │      │
	// │ a   │                │  b   │
	// │     │--------------> │      │
	// │     │                │      │
	// └─────┘                └──────┘
	c.TopLeft = geo.NewPoint(300, -90)
	{
		tunnels := buildTunnelsForTest(t, g)
		assert.Equal(t, 1, len(tunnels))
	}
}

func TestTunnelMultiple(t *testing.T) {
	g := layoutgraph.NewGraph()

	a := layoutgraph.NewNode(0, 1000, 1000)
	b := layoutgraph.NewNode(1, 1000, 1000)

	a.TopLeft = geo.NewPoint(0, 0)
	b.TopLeft = geo.NewPoint(5000, 0)

	g.AddNodeUnchecked(a)
	g.AddNodeUnchecked(b)

	g.Connect(a, b)
	g.Connect(a, b)
	g.Connect(a, b)

	{
		tunnels := buildTunnelsForTest(t, g)
		assert.Equal(t, 3, len(tunnels))
	}

	// Overlap restricted to the closed outer 5% corners produces no tunnels.
	cornerMargin := b.Height * layoutgraph.SidePortMarginFraction
	b.TopLeft.Y = b.Height - cornerMargin
	{
		tunnels := buildTunnelsForTest(t, g)
		assert.Equal(t, 0, len(tunnels))
	}

	// Moved down so only 2*segmentSpacingBuffer of the open [5%, 95%] span overlaps.
	b.TopLeft.Y = b.Height - 2*cornerMargin - 2*segmentSpacingBuffer

	{
		tunnels := buildTunnelsForTest(t, g)
		assert.Equal(t, 2, len(tunnels))
	}

	b.TopLeft.Y = 0

	// Obscures middle leaving only the closed outer corners open: no tunnels.
	c := layoutgraph.NewNode(2, 1000, b.Height-cornerMargin*2)
	c.TopLeft = geo.NewPoint(3000, cornerMargin)
	g.AddNodeUnchecked(c)
	{
		tunnels := buildTunnelsForTest(t, g)
		assert.Equal(t, 0, len(tunnels))
	}

	// Obscures middle just enough to allow 2 tunnels inside the open [5%, 95%] span.
	// ┌─────┐                ┌──────┐
	// │     ├───────────────►│      │
	// │     │                │      │
	// │     │    ┌─────┐     │      │
	// │ a   │    │ c   │     │  b   │
	// │     │    └─────┘     │      │
	// │     │                │      │
	// │     ├───────────────►│      │
	// └─────┘                └──────┘
	c.Height = b.Height - 2*(cornerMargin+segmentSpacingBuffer)
	c.TopLeft = geo.NewPoint(3000, cornerMargin+segmentSpacingBuffer)
	{
		tunnels := buildTunnelsForTest(t, g)
		assert.Equal(t, 2, len(tunnels))
	}

	// Add another obstacle to obscure the top tunnel
	//            ┌───┐
	// ┌─────┐    │d  │       ┌──────┐
	// │     │    └───┘       │      │
	// │     │                │      │
	// │     │    ┌─────┐     │      │
	// │ a   │    │ c   │     │  b   │
	// │     │    └─────┘     │      │
	// │     │                │      │
	// │     ├───────────────►│      │
	// └─────┘                └──────┘
	d := layoutgraph.NewNode(3, 1000, cornerMargin+segmentSpacingBuffer)
	d.TopLeft = geo.NewPoint(3000, 0)
	g.AddNodeUnchecked(d)
	{
		tunnels := buildTunnelsForTest(t, g)
		assert.Equal(t, 1, len(tunnels))
	}
}

func TestNarrowGridEntry(t *testing.T) {
	g := layoutgraph.NewGraph()
	frame := layoutgraph.NewNode(1, 119, 130)
	frame.TopLeft = geo.NewPoint(40, 230)
	g.AddNewNodeToContainer(nil, frame)
	cell := layoutgraph.NewNode(2, 39, 44)
	cell.TopLeft = geo.NewPoint(80, 270)
	cell.GridCell = true
	g.AddNewNodeToContainer(frame, cell)
	peer := layoutgraph.NewNode(3, 210, 120)
	peer.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(nil, peer)
	g.Connect(cell, peer)

	assert.Len(t, buildTunnelsForTest(t, g), 1)

	// A wide grid cell pointing into an ordinary container cannot
	// claim the narrow face of that container's child.
	cell.GridCell, peer.GridCell = false, true
	assert.Empty(t, buildTunnelsForTest(t, g))
	cell.GridCell, peer.GridCell = true, false

	// A one-pixel obstruction still leaves a large fraction of the
	// cell visible, but the full face is no longer clear.
	blocker := layoutgraph.NewNode(4, 50, 50)
	blocker.TopLeft = geo.NewPoint(31, 150)
	g.AddNewNodeToContainer(nil, blocker)
	assert.Empty(t, buildTunnelsForTest(t, g))

	blocker.TopLeft.X = 200
	g.Connect(cell, peer)
	assert.Empty(t, buildTunnelsForTest(t, g))
}

func TestNarrowSequenceStepKeepsVerticalTunnel(t *testing.T) {
	g := layoutgraph.NewGraph()
	step := layoutgraph.NewNode(0, 30, 40)
	step.TopLeft = geo.NewPoint(0, 0)
	peer := layoutgraph.NewNode(1, 30, 40)
	peer.TopLeft = geo.NewPoint(0, 100)
	step.Sequence = &layoutgraph.Sequence{Nodes: []*layoutgraph.Node{step, layoutgraph.NewNode(2, 30, 40)}}
	g.AddNodeUnchecked(step)
	g.AddNodeUnchecked(peer)

	guard, err := newRouteWorkGuard(t.Context(), "test", 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]*layoutgraph.Node{{step, peer}, {peer, step}} {
		ranges, horizontal, err := tunnelRangesBetweenGuarded(g, pair[0], pair[1], false, guard)
		if err != nil || horizontal || len(ranges) != 1 || ranges[0].start != 0 || ranges[0].end != 15 {
			t.Fatalf("vertical tunnel on 30 px step = %v (horizontal %v, err %v)", ranges, horizontal, err)
		}
	}
}

func TestMakeStraightLineRespectsOpenSideBounds(t *testing.T) {
	t.Run("rejects_corner_only_overlap", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		a := layoutgraph.NewNode(0, 200, 100)
		a.TopLeft = geo.NewPoint(0, 0)
		b := layoutgraph.NewNode(1, 200, 100)
		// Overlap is [192, 200] (outer 4% of both sides), outside [5%, 95%].
		b.TopLeft = geo.NewPoint(192, 200)
		g.AddNodeUnchecked(a)
		g.AddNodeUnchecked(b)

		e := g.Connect(a, b)
		e.Points = []*geo.Point{
			geo.NewPoint(100, 100),
			geo.NewPoint(100, 150),
			geo.NewPoint(292, 150),
			geo.NewPoint(292, 200),
		}

		guard, err := newRouteWorkGuard(t.Context(), "test", 1000)
		if err != nil {
			t.Fatal(err)
		}
		made, err := makeStraightLineGuarded(g, e, map[geo.Point]struct{}{}, guard)
		if err != nil {
			t.Fatal(err)
		}
		assert.False(t, made, "should not straighten into outer 5%% corner overlap")
		assert.Len(t, e.Points, 4)
	})

	t.Run("accepts_open_side_overlap", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		a := layoutgraph.NewNode(0, 200, 100)
		a.TopLeft = geo.NewPoint(0, 0)
		b := layoutgraph.NewNode(1, 200, 100)
		// Open ranges: a=[10, 190], b=[140, 320] -> overlap [140, 190].
		b.TopLeft = geo.NewPoint(130, 200)
		g.AddNodeUnchecked(a)
		g.AddNodeUnchecked(b)

		e := g.Connect(a, b)
		e.Points = []*geo.Point{
			geo.NewPoint(100, 100),
			geo.NewPoint(100, 150),
			geo.NewPoint(230, 150),
			geo.NewPoint(230, 200),
		}

		guard, err := newRouteWorkGuard(t.Context(), "test", 1000)
		if err != nil {
			t.Fatal(err)
		}
		made, err := makeStraightLineGuarded(g, e, map[geo.Point]struct{}{}, guard)
		if err != nil {
			t.Fatal(err)
		}
		assert.True(t, made)
		assert.Len(t, e.Points, 2)
		assert.GreaterOrEqual(t, e.Points[0].X, 140.0)
		assert.LessOrEqual(t, e.Points[0].X, 190.0)
	})
}
