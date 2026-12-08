package labeling

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestWideContainerTitleStaysOnTopBottomOverSideEscape(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	c := layoutgraph.NewNode(1, 900, 180)
	c.SetContainer(true)
	c.TopLeft = geo.NewPoint(100, 200)
	c.Label = &layoutgraph.Label{Text: "High-Throughput Distributed Stream Processing Engine", Width: 860, Height: 24}
	g.AddNewNodeToContainer(nil, c)

	child := layoutgraph.NewNode(2, 120, 60)
	child.TopLeft = geo.NewPoint(490, 260)
	g.AddNewNodeToContainer(c, child)

	topPeer := layoutgraph.NewNode(3, 120, 60)
	topPeer.TopLeft = geo.NewPoint(490, 60)
	g.AddNewNodeToContainer(nil, topPeer)

	bottomPeer := layoutgraph.NewNode(4, 120, 60)
	bottomPeer.TopLeft = geo.NewPoint(490, 460)
	g.AddNewNodeToContainer(nil, bottomPeer)

	// Vertical wires entering the top face and leaving the bottom face cross the
	// wide title band on both faces, leaving OutsideLeftMiddle / OutsideRightMiddle
	// wire-free. A wide title (>= 50% of container width) must stay on its
	// primary top/bottom face instead of ejecting sideways.
	inEdge := g.Connect(topPeer, child)
	inEdge.ID = 10
	inEdge.Points = []*geo.Point{geo.NewPoint(550, 120), geo.NewPoint(550, 260)}

	outEdge := g.Connect(child, bottomPeer)
	outEdge.ID = 11
	outEdge.Points = []*geo.Point{geo.NewPoint(550, 320), geo.NewPoint(550, 460)}

	require.NoError(t, Place(context.Background(), g))
	assert.False(t, isSideOutsideLabel(c.Label.Position), "wide container title must not eject to side-outside position %s", c.Label.Position)
	assert.Equal(t, label.InsideTopCenter, c.Label.Position)
}

func TestWideContainerTitleAllowsSideFallbackOnSolidOverlap(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	c := layoutgraph.NewNode(1, 300, 140)
	c.SetContainer(true)
	c.TopLeft = geo.NewPoint(400, 200)
	c.Label = &layoutgraph.Label{Text: "Wide Title Blocking Top And Bottom", Width: 260, Height: 24}
	g.AddNewNodeToContainer(nil, c)

	// Fill inside and outside top/bottom faces with solid blockers so every
	// top/bottom slot has an exact solid overlap.
	blockers := []geo.Box{
		{TopLeft: geo.NewPoint(410, 160), Width: 280, Height: 35}, // outside top
		{TopLeft: geo.NewPoint(410, 205), Width: 280, Height: 40}, // inside top
		{TopLeft: geo.NewPoint(410, 250), Width: 280, Height: 40}, // inside middle
		{TopLeft: geo.NewPoint(410, 295), Width: 280, Height: 40}, // inside bottom
		{TopLeft: geo.NewPoint(410, 345), Width: 280, Height: 35}, // outside bottom
	}
	for i, b := range blockers {
		n := layoutgraph.NewNode(layoutgraph.EntityID(10+i), b.Width, b.Height)
		n.TopLeft = b.TopLeft
		if i >= 1 && i <= 3 {
			g.AddNewNodeToContainer(c, n)
		} else {
			g.AddNewNodeToContainer(nil, n)
		}
	}

	require.NoError(t, Place(context.Background(), g))
	assert.True(t, isSideOutsideLabel(c.Label.Position), "side-outside fallback should remain available when all top/bottom slots hit solid shapes, got %s", c.Label.Position)
}

func TestNarrowTitleOnWideContainerMayUseSideOutside(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	c := layoutgraph.NewNode(1, 700, 180)
	c.SetContainer(true)
	c.TopLeft = geo.NewPoint(300, 200)
	c.Label = &layoutgraph.Label{Text: "Value layer", Width: 110, Height: 20}
	g.AddNewNodeToContainer(nil, c)

	child := layoutgraph.NewNode(2, 560, 60)
	child.TopLeft = geo.NewPoint(370, 260)
	g.AddNewNodeToContainer(c, child)

	// Dense vertical wires across the entire top and bottom faces of the wide
	// container, leaving no clean top/bottom slot for the compact 110px title.
	for i := 0; i < 8; i++ {
		x := 340.0 + float64(i)*90.0
		topNode := layoutgraph.NewNode(layoutgraph.EntityID(100+i), 20, 20)
		topNode.TopLeft = geo.NewPoint(x-10, 80)
		g.AddNewNodeToContainer(nil, topNode)

		botNode := layoutgraph.NewNode(layoutgraph.EntityID(200+i), 20, 20)
		botNode.TopLeft = geo.NewPoint(x-10, 480)
		g.AddNewNodeToContainer(nil, botNode)

		e1 := g.Connect(topNode, child)
		e1.ID = layoutgraph.EntityID(300 + i)
		e1.Points = []*geo.Point{geo.NewPoint(x, 100), geo.NewPoint(x, 260)}

		e2 := g.Connect(child, botNode)
		e2.ID = layoutgraph.EntityID(400 + i)
		e2.Points = []*geo.Point{geo.NewPoint(x, 320), geo.NewPoint(x, 480)}
	}

	require.NoError(t, Place(context.Background(), g))
	assert.True(t, isSideOutsideLabel(c.Label.Position), "narrow title (< 50%% of container width) should still be allowed to use side-outside, got %s", c.Label.Position)
}

func TestExplicitOutsideLeftContainerTitlePreserved(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	c := layoutgraph.NewNode(1, 900, 180)
	c.SetContainer(true)
	c.TopLeft = geo.NewPoint(100, 200)
	c.Label = &layoutgraph.Label{Text: "Pinned Side Title", Width: 800, Height: 24, Position: label.OutsideLeftMiddle}
	c.Label.FixPosition()
	g.AddNewNodeToContainer(nil, c)

	child := layoutgraph.NewNode(2, 100, 60)
	child.TopLeft = geo.NewPoint(500, 260)
	g.AddNewNodeToContainer(c, child)

	require.NoError(t, Place(context.Background(), g))
	assert.Equal(t, label.OutsideLeftMiddle, c.Label.Position)
}
