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

func TestContainerIconLeavesInsideTopCenterForTitle(t *testing.T) {
	t.Parallel()

	t.Run("unfixed icon yields InsideTopCenter to container title", func(t *testing.T) {
		t.Parallel()

		g := layoutgraph.NewGraph()
		c := layoutgraph.NewNode(1, 360, 260)
		c.SetContainer(true)
		c.TopLeft = geo.NewPoint(0, 0)
		c.Icon = &layoutgraph.Icon{}
		c.Label = &layoutgraph.Label{Text: "VPC 1", Width: 60, Height: 20}
		g.AddNewNodeToContainer(nil, c)

		child := layoutgraph.NewNode(2, 100, 60)
		child.TopLeft = geo.NewPoint(130, 110)
		g.AddNewNodeToContainer(c, child)

		require.NoError(t, Place(context.Background(), g))
		assert.Equal(t, label.InsideTopLeft, c.Icon.Position, "container icon should prefer InsideTopLeft over InsideTopCenter")
		assert.Equal(t, label.InsideTopCenter, c.Label.Position, "container title should retain InsideTopCenter")
	})

	t.Run("negative control: empty container label or fixed top-left title keeps default icon order", func(t *testing.T) {
		t.Parallel()

		emptyLabel := layoutgraph.NewNode(1, 300, 200)
		emptyLabel.SetContainer(true)
		emptyLabel.Label = &layoutgraph.Label{Text: "", Width: 0, Height: 0}
		assert.Equal(t, label.InsideTopCenter, iconPositionPreferences(emptyLabel)[0])

		fixedTopLeft := layoutgraph.NewNode(2, 300, 200)
		fixedTopLeft.SetContainer(true)
		fixedTopLeft.Label = &layoutgraph.Label{Text: "Title", Width: 50, Height: 20, Position: label.InsideTopLeft}
		fixedTopLeft.Label.FixPosition()
		assert.Equal(t, label.InsideTopCenter, iconPositionPreferences(fixedTopLeft)[0])
	})
}

func TestNodeLabelScoringPrefersPaddingNearMissOverExactOverlap(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	// Small node whose label cannot fit inside (width 90 > node width 60),
	// forcing outside positions: OutsideTopCenter, OutsideBottomCenter, OutsideLeftMiddle, OutsideRightMiddle.
	n := layoutgraph.NewNode(1, 60, 40)
	n.TopLeft = geo.NewPoint(200, 200)
	n.Label = &layoutgraph.Label{Text: "Service A", Width: 90, Height: 20}
	g.AddNewNodeToContainer(nil, n)

	// Place blockers so:
	// - OutsideTopCenter (y in [175, 195], x in [185, 275]) has an EXACT overlap with 1 blocker.
	// - OutsideBottomCenter (y in [245, 265], x in [185, 275]) has ZERO exact overlap,
	//   but 2 blockers sit 2px away (within 5px label.PADDING -> paddedScore=2, exactScore=0).
	// - OutsideLeftMiddle and OutsideRightMiddle each have 2 exact overlaps so they cannot win.
	topExact := layoutgraph.NewNode(2, 40, 20)
	topExact.TopLeft = geo.NewPoint(210, 175)
	g.AddNewNodeToContainer(nil, topExact)

	botNearL := layoutgraph.NewNode(3, 20, 20)
	botNearL.TopLeft = geo.NewPoint(163, 245) // right=183, 2px gap to label left=185 (padded overlap, exact=0)
	g.AddNewNodeToContainer(nil, botNearL)

	botNearR := layoutgraph.NewNode(4, 20, 20)
	botNearR.TopLeft = geo.NewPoint(277, 245) // left=277, 2px gap to label right=275 (padded overlap, exact=0)
	g.AddNewNodeToContainer(nil, botNearR)

	leftExact1 := layoutgraph.NewNode(5, 40, 30)
	leftExact1.TopLeft = geo.NewPoint(110, 205)
	g.AddNewNodeToContainer(nil, leftExact1)
	leftExact2 := layoutgraph.NewNode(6, 40, 30)
	leftExact2.TopLeft = geo.NewPoint(155, 205)
	g.AddNewNodeToContainer(nil, leftExact2)

	rightExact1 := layoutgraph.NewNode(7, 40, 30)
	rightExact1.TopLeft = geo.NewPoint(270, 205)
	g.AddNewNodeToContainer(nil, rightExact1)
	rightExact2 := layoutgraph.NewNode(8, 40, 30)
	rightExact2.TopLeft = geo.NewPoint(315, 205)
	g.AddNewNodeToContainer(nil, rightExact2)

	// Block diagonal outside corners as well so the choice is cleanly between
	// OutsideTopCenter (1 exact overlap, padded=1) and OutsideBottomCenter (0 exact, padded=2).
	for i, pt := range []*geo.Point{
		geo.NewPoint(140, 175),
		geo.NewPoint(280, 175),
		geo.NewPoint(120, 250),
		geo.NewPoint(300, 250),
	} {
		b := layoutgraph.NewNode(layoutgraph.EntityID(20+i), 30, 30)
		b.TopLeft = pt
		g.AddNewNodeToContainer(nil, b)
	}

	require.NoError(t, Place(context.Background(), g))
	assert.Equal(t, label.OutsideBottomCenter, n.Label.Position,
		"label should pick snug unoccluded OutsideBottomCenter (0 exact, 2 near-miss) over OutsideTopCenter (1 exact collision)")
}
