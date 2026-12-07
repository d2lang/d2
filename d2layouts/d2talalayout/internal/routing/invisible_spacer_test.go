package routing

import (
	"context"
	"math"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestRouteEdgesTraversesFullHeightInvisibleSpacer(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	left := layoutgraph.NewNode(1, 120, 60)
	left.TopLeft = geo.NewPoint(0, 60)
	g.AddNewNodeToContainer(nil, left)

	// Full-height invisible spacer separating left and right columns.
	spacer := layoutgraph.NewNode(2, 10, 300)
	spacer.TopLeft = geo.NewPoint(150, 0)
	spacer.IsInvisible = true
	g.AddNewNodeToContainer(nil, spacer)

	right := layoutgraph.NewNode(3, 120, 60)
	right.TopLeft = geo.NewPoint(190, 60)
	g.AddNewNodeToContainer(nil, right)

	rightLower := layoutgraph.NewNode(4, 120, 60)
	rightLower.TopLeft = geo.NewPoint(190, 180)
	g.AddNewNodeToContainer(nil, rightLower)

	e1 := g.Connect(left, right)
	e2 := g.Connect(left, rightLower)

	if err := RouteEdges(context.Background(), g, []*layoutgraph.Edge{e1, e2}); err != nil {
		t.Fatalf("RouteEdges failed: %v", err)
	}

	// Both edges must cross directly through the interior gutter rather than looping outside [0, 300].
	for _, e := range []*layoutgraph.Edge{e1, e2} {
		if len(e.Points) < 2 {
			t.Fatalf("edge %d has no route", e.ID)
		}
		for _, pt := range e.Points {
			if pt.Y < 20 || pt.Y > 280 {
				t.Errorf("edge %d detoured outside gutter around invisible spacer: pts=%+v", e.ID, e.Points)
				break
			}
		}
	}
	// Aligned edge e1 should take a straight horizontal route across the invisible spacer.
	if len(e1.Points) != 2 || math.Abs(e1.Points[0].Y-e1.Points[1].Y) > 1 {
		t.Errorf("expected aligned edge e1 to route straight horizontally across invisible spacer, got %+v", e1.Points)
	}
}

func TestStandaloneBalanceAvoidsVisibleContainerTitle(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	container := layoutgraph.NewNode(1, 200, 180)
	container.TopLeft = geo.NewPoint(0, 100)
	container.Label = &layoutgraph.Label{
		Text:     "ERP",
		Width:    40,
		Height:   20,
		Position: label.InsideTopCenter,
	}
	container.Label.FixPosition()
	g.AddNewNodeToContainer(nil, container)

	child := layoutgraph.NewNode(2, 160, 60)
	child.TopLeft = geo.NewPoint(20, 160)
	g.AddNewNodeToContainer(container, child)

	topNode := layoutgraph.NewNode(3, 60, 40)
	topNode.TopLeft = geo.NewPoint(140, 0)
	g.AddNewNodeToContainer(nil, topNode)

	edge := g.Connect(topNode, child)

	if err := RouteEdges(context.Background(), g, []*layoutgraph.Edge{edge}); err != nil {
		t.Fatalf("RouteEdges failed: %v", err)
	}

	tl := container.LabelTopLeft(container.Label.Position, container.Label.Width, container.Label.Height)
	titleBox := geo.Box{TopLeft: tl, Width: container.Label.Width, Height: container.Label.Height}
	for i := 0; i+1 < len(edge.Points); i++ {
		if segmentIntersectsBox(edge.Points[i], edge.Points[i+1], &titleBox) {
			t.Fatalf("balanced standalone route intersects container title box %+v: pts=%+v", titleBox, edge.Points)
		}
	}
}

func TestRouteEdgesUnsetContainerLabelPositionSafe(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	container := layoutgraph.NewNode(1, 200, 180)
	container.TopLeft = geo.NewPoint(0, 100)
	container.Label = &layoutgraph.Label{
		Text:     "UnplacedTitle",
		Width:    100,
		Height:   24,
		Position: label.Unset,
	}
	g.AddNewNodeToContainer(nil, container)

	child := layoutgraph.NewNode(2, 80, 50)
	child.TopLeft = geo.NewPoint(20, 160)
	g.AddNewNodeToContainer(container, child)

	topNode := layoutgraph.NewNode(3, 60, 40)
	topNode.TopLeft = geo.NewPoint(20, 0)
	g.AddNewNodeToContainer(nil, topNode)

	edge := g.Connect(topNode, child)
	guard, err := newRouteWorkGuard(context.Background(), "unset container title", 100)
	if err != nil {
		t.Fatalf("newRouteWorkGuard failed: %v", err)
	}
	titles, err := collectVisibleContainerTitleBoxes(g, guard)
	if err != nil {
		t.Fatalf("collectVisibleContainerTitleBoxes failed: %v", err)
	}
	if len(titles) != 0 {
		t.Fatalf("expected 0 container titles for label.Unset, got %d", len(titles))
	}
	if err := RouteEdges(context.Background(), g, []*layoutgraph.Edge{edge}); err != nil {
		t.Fatalf("RouteEdges failed with label.Unset container title: %v", err)
	}
	if len(edge.Points) < 2 {
		t.Fatalf("expected routed edge, got %+v", edge.Points)
	}
}

func TestStraightFallbackRevertsOnVisibleContainerTitleHit(t *testing.T) {
	t.Parallel()

	// Align only the center ports of topNode and child across a narrow centered
	// container title while side ports stay offset. With WithAvoidNodeLabels, OVG
	// avoids the title via a multi-segment detour; tryStraightEdgeFallbackGuarded
	// then proposes the straight center line straight through the title, and
	// RouteEdges must revert it.
	g := layoutgraph.NewGraph()
	container := layoutgraph.NewNode(1, 240, 200)
	container.TopLeft = geo.NewPoint(0, 100)
	container.Label = &layoutgraph.Label{
		Text:     "Title",
		Width:    30,
		Height:   24,
		Position: label.InsideTopCenter,
	}
	container.Label.FixPosition()
	g.AddNewNodeToContainer(nil, container)

	child := layoutgraph.NewNode(2, 80, 40)
	child.TopLeft = geo.NewPoint(80, 200)
	g.AddNewNodeToContainer(container, child)

	topNode := layoutgraph.NewNode(3, 120, 40)
	topNode.TopLeft = geo.NewPoint(60, 0)
	g.AddNewNodeToContainer(nil, topNode)

	edge := g.Connect(topNode, child)
	ctx := WithAvoidNodeLabels(context.Background())
	if err := RouteEdges(ctx, g, []*layoutgraph.Edge{edge}); err != nil {
		t.Fatalf("RouteEdges failed: %v", err)
	}

	tl := container.LabelTopLeft(container.Label.Position, container.Label.Width, container.Label.Height)
	titleBox := geo.Box{TopLeft: tl, Width: container.Label.Width, Height: container.Label.Height}
	if len(edge.Points) <= 2 {
		t.Fatalf("expected non-straight route avoiding container title, got pts=%+v", edge.Points)
	}
	for i := 0; i+1 < len(edge.Points); i++ {
		if segmentIntersectsBox(edge.Points[i], edge.Points[i+1], &titleBox) {
			t.Fatalf("route intersected visible container title box %+v after straight fallback: pts=%+v", titleBox, edge.Points)
		}
	}

	// Non-vacuous control: verify tryStraightEdgeFallbackGuarded actually proposes
	// a straight replacement that hits titleBox so we know RouteEdges reverted it.
	guard, err := newRouteWorkGuard(ctx, "straight fallback control", maxRouteStageWorkUnits)
	if err != nil {
		t.Fatalf("newRouteWorkGuard failed: %v", err)
	}
	changed, err := tryStraightEdgeFallbackGuarded(g, edge, guard)
	if err != nil {
		t.Fatalf("tryStraightEdgeFallbackGuarded failed: %v", err)
	}
	if !changed {
		t.Fatalf("expected tryStraightEdgeFallbackGuarded to propose a straight replacement on routed edge %+v", edge.Points)
	}
	hitTitle := false
	for i := 0; i+1 < len(edge.Points); i++ {
		if segmentIntersectsBox(edge.Points[i], edge.Points[i+1], &titleBox) {
			hitTitle = true
			break
		}
	}
	if !hitTitle {
		t.Fatalf("expected unguarded straight fallback %+v to intersect container title %+v", edge.Points, titleBox)
	}
}
