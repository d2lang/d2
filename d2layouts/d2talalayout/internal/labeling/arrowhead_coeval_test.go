package labeling

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

func TestPlaceCoEvaluatesArrowheadFlipAgainstAdjacentWire(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	a := layoutgraph.NewNode(1, 80, 60)
	a.TopLeft = geo.NewPoint(0, 100)
	b := layoutgraph.NewNode(2, 80, 60)
	b.TopLeft = geo.NewPoint(360, 100)
	c := layoutgraph.NewNode(3, 80, 60)
	c.TopLeft = geo.NewPoint(0, 40)
	d := layoutgraph.NewNode(4, 80, 60)
	d.TopLeft = geo.NewPoint(360, 40)
	for _, n := range []*layoutgraph.Node{a, b, c, d} {
		g.AddNewNodeToContainer(nil, n)
	}

	// Main horizontal edge a -> b at y=130 with BOTH a main caption and a target arrowhead label.
	// EndpointLabelLane flips the arrowhead label to the opposite vertical side of the wire
	// depending on whether the main caption sits above (OutsideTopCenter) or below (OutsideBottomCenter).
	e := g.Connect(a, b)
	e.ID = 1
	e.TargetArrowhead = layoutgraph.TriangleArrowhead
	e.Points = []*geo.Point{geo.NewPoint(80, 130), geo.NewPoint(360, 130)}
	e.Label = &layoutgraph.Label{Text: "request", Width: 60, Height: 18}
	e.TargetArrowheadLabel = &layoutgraph.Label{Text: "0..*", Width: 30, Height: 18}

	// Determine where the target arrowhead label docks when the caption is at OutsideBottomCenter vs OutsideTopCenter.
	e.Label.Position = label.OutsideBottomCenter
	ahWhenCaptionBottom := PositionArrowheadLabel(e, true, e.Points)
	e.Label.Position = label.OutsideTopCenter
	ahWhenCaptionTop := PositionArrowheadLabel(e, true, e.Points)
	e.Label.Position = label.Unset
	require.NotNil(t, ahWhenCaptionBottom)
	require.NotNil(t, ahWhenCaptionTop)
	require.NotEqual(t, ahWhenCaptionBottom.Box.TopLeft.Y, ahWhenCaptionTop.Box.TopLeft.Y,
		"fixture requires EndpointLabelLane to move the arrowhead label when caption flips sides")

	// Run an adjacent wire ONLY through ahWhenCaptionTop's box near the target end
	// (leaving the midpoint caption slots clear on both sides) so only a caption
	// choice that flips the arrowhead onto blockerWire incurs a conflict.
	wireX := ahWhenCaptionTop.Box.TopLeft.X + ahWhenCaptionTop.Box.Width/2
	wireY := ahWhenCaptionTop.Box.TopLeft.Y + ahWhenCaptionTop.Box.Height/2
	blockerWire := g.Connect(c, d)
	blockerWire.ID = 2
	blockerWire.Points = []*geo.Point{
		geo.NewPoint(wireX-30, wireY),
		geo.NewPoint(wireX+30, wireY),
	}

	require.NoError(t, Place(context.Background(), g))

	// Check the final rendered arrowhead box after Place chooses e.Label.Position.
	finalAH := PositionArrowheadLabel(e, true, e.Points)
	require.NotNil(t, finalAH)
	ahNode := &layoutgraph.Node{Box: finalAH.Box, Graph: g}
	ahNode.SetShape(shape.SQUARE_TYPE)
	assert.False(t, ahNode.OverlapsLine(blockerWire.Points[0], blockerWire.Points[1], 0),
		"co-evaluated caption placement must avoid flipping the target arrowhead label onto blockerWire")
}
