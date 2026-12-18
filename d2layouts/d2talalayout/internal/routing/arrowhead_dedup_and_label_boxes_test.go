package routing

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/labeling"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestArrowheadLabelAtExactPadding(t *testing.T) {
	t.Parallel()

	// The router scores the last leg into a Redis node before it has
	// the full path. The 21 px badge ends exactly 5 px above the node.
	g := layoutgraph.NewGraph()
	src := layoutgraph.NewNode(1, 100, 60)
	src.TopLeft = geo.NewPoint(1836, 1600)
	dst := layoutgraph.NewNode(2, 180, 160)
	dst.TopLeft = geo.NewPoint(1796, 1794)
	g.AddNewNodeToContainer(nil, src)
	g.AddNewNodeToContainer(nil, dst)
	edge := g.Connect(src, dst)
	edge.TargetArrowheadLabel = &layoutgraph.Label{Text: "6379", Width: 40, Height: 21}
	leg := geo.Route{{X: 1886, Y: 1774}, {X: 1886, Y: 1794}}
	badge := labeling.PositionArrowheadLabel(edge, true, leg)
	guard, err := newRouteWorkGuard(context.Background(), t.Name(), maxRouteStageWorkUnits)
	require.NoError(t, err)

	cost := func() float64 {
		t.Helper()
		c, err := positionedArrowheadLabelCostGuarded(*badge, []*layoutgraph.Node{dst}, nil, nil, nil, guard)
		require.NoError(t, err)
		return c
	}
	assert.Zero(t, cost(), "a label at the required distance must fit")
	badge.TopLeft.Y += 0.01
	assert.Positive(t, cost(), "a label inside the required gap must still pay the penalty")
}

func TestPositionedArrowheadLabelCostRejectsOffsetSameText(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	a := layoutgraph.NewNode(1, 80, 60)
	a.TopLeft = geo.NewPoint(0, 0)
	b := layoutgraph.NewNode(2, 80, 60)
	b.TopLeft = geo.NewPoint(200, 0)
	g.AddNewNodeToContainer(nil, a)
	g.AddNewNodeToContainer(nil, b)

	e1 := g.Connect(a, b)
	e2 := g.Connect(a, b)

	existing := labeling.PositionedArrowheadLabel{
		Box:      *geo.NewBox(geo.NewPoint(160, 20), 28, 16),
		Edge:     e1,
		IsTarget: true,
		Text:     "0..*",
	}

	// Same text at the exact same anchor (within 1px) merges cleanly.
	coincident := labeling.PositionedArrowheadLabel{
		Box:      *geo.NewBox(geo.NewPoint(160.5, 20.5), 28, 16),
		Edge:     e2,
		IsTarget: true,
		Text:     "0..*",
	}
	guard, err := newRouteWorkGuard(context.Background(), "TestArrowheadDedup", maxRouteStageWorkUnits)
	require.NoError(t, err)
	costCoincident, err := positionedArrowheadLabelCostGuarded(coincident, nil, []labeling.PositionedArrowheadLabel{existing}, nil, nil, guard)
	require.NoError(t, err)
	assert.False(t, math.IsInf(costCoincident, 1), "coincident same-text badges within 1px should remain allowed")

	// Same text offset by 3.5px still overlaps as a double-vision stack and must be rejected.
	offsetSameText := labeling.PositionedArrowheadLabel{
		Box:      *geo.NewBox(geo.NewPoint(160, 23.5), 28, 16),
		Edge:     e2,
		IsTarget: true,
		Text:     "0..*",
	}
	costOffset, err := positionedArrowheadLabelCostGuarded(offsetSameText, nil, []labeling.PositionedArrowheadLabel{existing}, nil, nil, guard)
	require.NoError(t, err)
	assert.True(t, math.IsInf(costOffset, 1), "offset overlapping same-text badges must be rejected with +Inf")

	// Same text at the same anchor with mismatched dimensions (different font size) must also be rejected.
	mismatchedSize := labeling.PositionedArrowheadLabel{
		Box:      *geo.NewBox(geo.NewPoint(160, 20), 42, 24),
		Edge:     e2,
		IsTarget: true,
		Text:     "0..*",
	}
	costMismatchedSize, err := positionedArrowheadLabelCostGuarded(mismatchedSize, nil, []labeling.PositionedArrowheadLabel{existing}, nil, nil, guard)
	require.NoError(t, err)
	assert.True(t, math.IsInf(costMismatchedSize, 1), "same-text badges with mismatched dimensions must be rejected with +Inf")
}

func TestRouteEdgesAvoidsPreExistingEdgeLabels(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	top := layoutgraph.NewNode(1, 100, 60)
	top.TopLeft = geo.NewPoint(200, 0)
	bot := layoutgraph.NewNode(2, 100, 60)
	bot.TopLeft = geo.NewPoint(200, 300)
	left := layoutgraph.NewNode(3, 80, 60)
	left.TopLeft = geo.NewPoint(0, 150)
	right := layoutgraph.NewNode(4, 80, 60)
	right.TopLeft = geo.NewPoint(420, 150)
	for _, n := range []*layoutgraph.Node{top, bot, left, right} {
		g.AddNewNodeToContainer(nil, n)
	}

	// Pre-existing horizontal edge with a placed label centered right at x=250, y=180
	// directly in the straight vertical path between top and bot.
	existing := g.Connect(left, right)
	existing.ID = 10
	existing.Points = []*geo.Point{geo.NewPoint(80, 180), geo.NewPoint(420, 180)}
	existing.Label = &layoutgraph.Label{
		Text:     "Refund Options (2)",
		Width:    120,
		Height:   24,
		Position: label.UnlockedMiddle,
	}
	existing.LabelPercentage = 0.5
	existingLabelTL := existing.LabelTopLeft(existing.Label.Position, existing.Label.Width, existing.Label.Height)
	existingLabelBox := geo.NewBox(existingLabelTL, existing.Label.Width, existing.Label.Height)

	// Newly selected vertical edge top -> bot.
	selected := g.Connect(top, bot)
	selected.ID = 11

	require.NoError(t, RouteEdges(context.Background(), g, []*layoutgraph.Edge{selected}))
	require.GreaterOrEqual(t, len(selected.Points), 2)

	// Verify unselected edge stayed completely immutable.
	assert.Equal(t, label.UnlockedMiddle, existing.Label.Position)
	assert.Equal(t, 0.5, existing.LabelPercentage)
	assert.Len(t, existing.Points, 2)

	// Verify the newly routed edge avoids slicing through existing's label box.
	for i := 0; i+1 < len(selected.Points); i++ {
		assert.Falsef(t, segmentIntersectsBox(selected.Points[i], selected.Points[i+1], existingLabelBox),
			"selected route segment %v -> %v must not slice through pre-existing edge label box %+v",
			selected.Points[i], selected.Points[i+1], existingLabelBox)
	}
}

func TestRouteLabelBoxesIgnoresInvisibleNodeLabels(t *testing.T) {
	t.Parallel()

	hidden := layoutgraph.NewNode(1, 80, 60)
	hidden.TopLeft = geo.NewPoint(100, 100)
	hidden.IsInvisible = true
	hidden.Label = &layoutgraph.Label{Text: "ghost", Width: 60, Height: 20, Position: label.InsideMiddleCenter}

	visible := layoutgraph.NewNode(2, 80, 60)
	visible.TopLeft = geo.NewPoint(300, 100)
	visible.Label = &layoutgraph.Label{Text: "real", Width: 60, Height: 20, Position: label.InsideMiddleCenter}

	boxes, err := newRouteLabelBoxes([]*layoutgraph.Node{hidden, visible}, nil, nil, nil)
	require.NoError(t, err)
	require.Len(t, boxes.boxes, 1, "invisible node labels must not be indexed as routing obstacles")
	assert.Equal(t, visible, boxes.nodes[0])
}

func TestBalanceRegularEdgesPreservesDetourAroundExistingEdgeLabel(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	top := layoutgraph.NewNode(1, 100, 60)
	top.TopLeft = geo.NewPoint(200, 0)
	bot := layoutgraph.NewNode(2, 100, 60)
	bot.TopLeft = geo.NewPoint(200, 300)
	left := layoutgraph.NewNode(3, 80, 60)
	left.TopLeft = geo.NewPoint(0, 150)
	right := layoutgraph.NewNode(4, 80, 60)
	right.TopLeft = geo.NewPoint(420, 150)
	for _, n := range []*layoutgraph.Node{top, bot, left, right} {
		g.AddNewNodeToContainer(nil, n)
	}

	existing := g.Connect(left, right)
	existing.ID = 10
	existing.Points = []*geo.Point{geo.NewPoint(80, 180), geo.NewPoint(420, 180)}
	existing.Label = &layoutgraph.Label{
		Text:     "Refund Options (2)",
		Width:    120,
		Height:   24,
		Position: label.UnlockedMiddle,
	}
	existing.LabelPercentage = 0.5
	existingLabelTL := existing.LabelTopLeft(existing.Label.Position, existing.Label.Width, existing.Label.Height)
	existingLabelBox := *geo.NewBox(existingLabelTL, existing.Label.Width, existing.Label.Height)

	// 4-turn U-detour exiting top's bottom face and entering bot's top face,
	// with vertical leg x=140 clearing existingLabelBox (x=[190, 310]).
	// Without label-box locking, balanceRegularEdgesGuarded slides x=140 to x=250
	// straight through existingLabelBox.
	selected := g.Connect(top, bot)
	selected.ID = 11
	selected.Points = []*geo.Point{
		geo.NewPoint(250, 60),
		geo.NewPoint(250, 110),
		geo.NewPoint(140, 110),
		geo.NewPoint(140, 250),
		geo.NewPoint(250, 250),
		geo.NewPoint(250, 300),
	}

	guard, err := newRouteWorkGuard(context.Background(), "TestBalanceDetourLabel", maxRouteStageWorkUnits)
	require.NoError(t, err)
	require.NoError(t, balanceRegularEdgesGuarded(g, []*layoutgraph.Edge{existing}, []*layoutgraph.Edge{selected}, []geo.Box{existingLabelBox}, guard))

	for i := 0; i+1 < len(selected.Points); i++ {
		assert.Falsef(t, segmentIntersectsBox(selected.Points[i], selected.Points[i+1], &existingLabelBox),
			"balanced detour segment %v -> %v must stay clear of pre-existing edge label box %+v",
			selected.Points[i], selected.Points[i+1], existingLabelBox)
	}
}

func TestRouteEdgesAvoidsPreExistingArrowheadLabel(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	left := layoutgraph.NewNode(1, 80, 60)
	left.TopLeft = geo.NewPoint(0, 150)
	right := layoutgraph.NewNode(2, 80, 60)
	right.TopLeft = geo.NewPoint(320, 150)
	top := layoutgraph.NewNode(3, 80, 60)
	top.TopLeft = geo.NewPoint(240, 0)
	bot := layoutgraph.NewNode(4, 80, 60)
	bot.TopLeft = geo.NewPoint(240, 300)
	for _, n := range []*layoutgraph.Node{left, right, top, bot} {
		g.AddNewNodeToContainer(nil, n)
	}

	existing := g.Connect(left, right)
	existing.ID = 20
	existing.Points = []*geo.Point{geo.NewPoint(80, 180), geo.NewPoint(320, 180)}
	existing.TargetArrowheadLabel = &layoutgraph.Label{
		Text:   "0..*",
		Width:  60,
		Height: 24,
	}
	pal := labeling.PositionArrowheadLabel(existing, true, existing.Points)
	require.NotNil(t, pal)
	require.NotNil(t, pal.Box.TopLeft)
	// Align top and bot horizontally right over the target arrowhead label box.
	centerX := pal.Box.TopLeft.X + pal.Box.Width/2
	top.TopLeft.X = centerX - top.Width/2
	bot.TopLeft.X = centerX - bot.Width/2

	selected := g.Connect(top, bot)
	selected.ID = 21

	require.NoError(t, RouteEdges(context.Background(), g, []*layoutgraph.Edge{selected}))
	require.GreaterOrEqual(t, len(selected.Points), 2)

	for i := 0; i+1 < len(selected.Points); i++ {
		assert.Falsef(t, segmentIntersectsBox(selected.Points[i], selected.Points[i+1], &pal.Box),
			"selected route segment %v -> %v must avoid pre-existing arrowhead label box %+v",
			selected.Points[i], selected.Points[i+1], pal.Box)
	}
}

func TestExistingIconWithoutTextIsARouteObstacle(t *testing.T) {
	edge := &layoutgraph.Edge{
		Points: geo.Route{{X: 0, Y: 40}, {X: 100, Y: 40}},
		Label: &layoutgraph.Label{
			Width: 32, Height: 32, Position: label.InsideMiddleCenter,
			StaticIcon: layoutgraph.StaticIcon{Position: label.InsideMiddleCenter},
		},
	}
	index, err := newRouteLabelBoxes(nil, []*layoutgraph.Edge{edge}, nil, nil)
	require.NoError(t, err)
	require.Equal(t, []geo.Box{*geo.NewBox(geo.NewPoint(34, 24), 32, 32)}, index.edgeLabelBoxes())
}
