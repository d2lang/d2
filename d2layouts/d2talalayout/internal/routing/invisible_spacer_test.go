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

func TestContainerInsideLabelBoxPadsHorizontalMargin(t *testing.T) {
	t.Parallel()

	t.Run("inside container title pads horizontally while border, outside, overflowing, and invalid labels stay safe", func(t *testing.T) {
		g := layoutgraph.NewGraph()

		// 1. Inside container title: [360, 558] -> padded horizontally by label.PADDING (5) to [355, 563].
		insideBox := layoutgraph.NewNode(1, 218, 190)
		insideBox.TopLeft = geo.NewPoint(350, 254)
		insideBox.Label = &layoutgraph.Label{Text: "ONLINE PORTALLLL", Width: 198, Height: 31, Position: label.InsideTopCenter}
		g.AddNewNodeToContainer(nil, insideBox)
		child1 := layoutgraph.NewNode(11, 40, 40)
		child1.TopLeft = geo.NewPoint(410, 314)
		g.AddNewNodeToContainer(insideBox, child1)

		// 2. BorderLeftMiddle container title must NOT have its exterior left half truncated.
		borderLeft := layoutgraph.NewNode(2, 120, 120)
		borderLeft.TopLeft = geo.NewPoint(100, 100)
		borderLeft.Label = &layoutgraph.Label{Text: "BorderLeft", Width: 60, Height: 20, Position: label.BorderLeftMiddle}
		g.AddNewNodeToContainer(nil, borderLeft)
		child2 := layoutgraph.NewNode(12, 30, 30)
		child2.TopLeft = geo.NewPoint(140, 140)
		g.AddNewNodeToContainer(borderLeft, child2)

		// 3. BorderRightMiddle container title must NOT have its exterior right half truncated.
		borderRight := layoutgraph.NewNode(3, 120, 120)
		borderRight.TopLeft = geo.NewPoint(700, 100)
		borderRight.Label = &layoutgraph.Label{Text: "BorderRight", Width: 60, Height: 20, Position: label.BorderRightMiddle}
		g.AddNewNodeToContainer(nil, borderRight)
		child3 := layoutgraph.NewNode(13, 30, 30)
		child3.TopLeft = geo.NewPoint(740, 140)
		g.AddNewNodeToContainer(borderRight, child3)

		// 4. Overflowing inside container label (wider than container) must NOT shrink below actual label width.
		overflowBox := layoutgraph.NewNode(4, 100, 120)
		overflowBox.TopLeft = geo.NewPoint(900, 100)
		overflowBox.Label = &layoutgraph.Label{Text: "VeryVeryWideTitle", Width: 160, Height: 20, Position: label.InsideTopCenter}
		g.AddNewNodeToContainer(nil, overflowBox)
		child4 := layoutgraph.NewNode(14, 30, 30)
		child4.TopLeft = geo.NewPoint(930, 150)
		g.AddNewNodeToContainer(overflowBox, child4)

		// 5. Degenerate / unset / nil-TopLeft / zero-size labels must be skipped cleanly without panicking.
		unsetNode := layoutgraph.NewNode(5, 60, 40)
		unsetNode.TopLeft = geo.NewPoint(0, 0)
		unsetNode.Label = &layoutgraph.Label{Text: "unset", Width: 30, Height: 14, Position: label.Unset}
		g.AddNewNodeToContainer(nil, unsetNode)

		nilTL := layoutgraph.NewNode(6, 60, 40)
		nilTL.Label = &layoutgraph.Label{Text: "nil-tl", Width: 30, Height: 14, Position: label.InsideTopCenter}
		g.AddNewNodeToContainer(nil, nilTL)

		zeroSize := layoutgraph.NewNode(7, 80, 60)
		zeroSize.TopLeft = geo.NewPoint(0, 80)
		zeroSize.Label = &layoutgraph.Label{Text: "zero", Width: 0, Height: 14, Position: label.InsideTopCenter}
		g.AddNewNodeToContainer(nil, zeroSize)

		boxes, err := newRouteLabelBoxes(g.Nodes, nil, nil, nil)
		if err != nil {
			t.Fatalf("newRouteLabelBoxes error: %v", err)
		}
		if len(boxes.boxes) != 4 {
			t.Fatalf("expected 4 valid label boxes, got %d", len(boxes.boxes))
		}
		byNode := make(map[*layoutgraph.Node]geo.Box, len(boxes.boxes))
		for i, n := range boxes.nodes {
			byNode[n] = boxes.boxes[i]
		}

		// Inside container title padded horizontally to [355, 563].
		ib := byNode[insideBox]
		if ib.TopLeft.X > 355.1 || ib.TopLeft.X+ib.Width < 562.9 {
			t.Fatalf("insideBox padded label = [%.1f, %.1f], want [355, 563]", ib.TopLeft.X, ib.TopLeft.X+ib.Width)
		}
		// BorderLeft preserves exterior left half [70, 130].
		bl := byNode[borderLeft]
		if bl.TopLeft.X > 70.1 || bl.Width < 59.9 {
			t.Fatalf("BorderLeft truncated: x=%.1f w=%.1f, want x=70 w=60", bl.TopLeft.X, bl.Width)
		}
		// BorderRight preserves exterior right half [790, 850].
		br := byNode[borderRight]
		if br.TopLeft.X+br.Width < 849.9 || br.Width < 59.9 {
			t.Fatalf("BorderRight truncated: x=%.1f w=%.1f, want x=790 w=60", br.TopLeft.X, br.Width)
		}
		// Overflowing inside label retains full 160px width [870, 1030].
		ob := byNode[overflowBox]
		if ob.Width < 159.9 || ob.TopLeft.X > 870.1 || ob.TopLeft.X+ob.Width < 1029.9 {
			t.Fatalf("overflowing inside label shrunk: x=%.1f w=%.1f, want [870, 1030]", ob.TopLeft.X, ob.Width)
		}
	})

	t.Run("RouteEdges with WithAvoidNodeLabels steps completely outside container right wall instead of grazing 5px title crack", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		// Mirror elk_shim's geometry: network wraps blocker [60,330] and container
		// [350,568] (198px title [360,558]), while src sits offset above [249,379]
		// so the straight L-route hits the title and the right corridor outside x=568
		// is the clean label-avoiding path (whereas unpadded [360,558] would squeeze
		// through the 5px hairline crack at x=563 inside container's right wall).
		network := layoutgraph.NewNode(9, 700, 520)
		network.TopLeft = geo.NewPoint(0, 194)
		g.AddNewNodeToContainer(nil, network)

		blocker := layoutgraph.NewNode(10, 270, 360)
		blocker.TopLeft = geo.NewPoint(60, 254)
		g.AddNewNodeToContainer(network, blocker)

		container := layoutgraph.NewNode(1, 218, 190)
		container.TopLeft = geo.NewPoint(350, 254)
		container.Label = &layoutgraph.Label{
			Text:     "ONLINE PORTALLLL",
			Width:    198,
			Height:   31,
			Position: label.InsideTopCenter,
		}
		container.Label.FixPosition()
		g.AddNewNodeToContainer(network, container)

		ui := layoutgraph.NewNode(2, 60, 70)
		ui.TopLeft = geo.NewPoint(410, 314)
		g.AddNewNodeToContainer(container, ui)

		// Place src above the right edge of container (X=[510, 610]): without
		// horizontal padding on ONLINE PORTALLLL ([360, 558]), OVG drops through
		// the 5px crack at x=563 inside container's right wall (x=568); with
		// padding ([355, 563]), OVG must step cleanly outside x >= 568.
		src := layoutgraph.NewNode(4, 100, 60)
		src.TopLeft = geo.NewPoint(510, 0)
		g.AddNewNodeToContainer(nil, src)

		edge := g.Connect(src, ui)
		g.ComputeNodeSpacing()
		g.ComputeCellSize()

		if err := RouteEdges(WithAvoidNodeLabels(context.Background()), g, []*layoutgraph.Edge{edge}); err != nil {
			t.Fatalf("RouteEdges error: %v", err)
		}
		// Every vertical segment crossing container's title band y=[254, 290] must
		// lie strictly outside container's right wall (x >= 568) or left wall (x <= 350).
		for i := 0; i+1 < len(edge.Points); i++ {
			a, b := edge.Points[i], edge.Points[i+1]
			if a.X == b.X && math.Min(a.Y, b.Y) < 290 && math.Max(a.Y, b.Y) > 254 {
				if a.X > 350 && a.X < 568 {
					t.Fatalf("vertical segment at x=%.1f grazed inside container wall [350, 568] through title band: pts=%+v", a.X, edge.Points)
				}
			}
		}
	})
}

func TestRouteEdgesAvoidsVisibleContainerTitleOnSmallGraph(t *testing.T) {
	t.Parallel()

	// Single-edge graph where g.TurnCost() is small (~15px): an external node
	// centered directly above a container's INSIDE_TOP_CENTER title and a child
	// beneath it must detour around the title even without WithAvoidNodeLabels.
	for _, tc := range []struct {
		name   string
		outH   float64
		gridY  float64
		titleH float64
		childY float64
		childH float64
	}{
		{name: "standard_top_margin", outH: 66, gridY: 126, titleH: 36, childY: 186, childH: 66},
		{name: "tight_top_margin", outH: 66, gridY: 126, titleH: 36, childY: 162, childH: 66},
		// Gap between out bottom (40) and child top (76) is 36 < 2*(MinRouteNodeClearance+1)=42,
		// exercising quickRoute's rejection of container inside-title intersections.
		{name: "quick_route_gap", outH: 40, gridY: 44, titleH: 18, childY: 76, childH: 50},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g := layoutgraph.NewGraph()
			grid := layoutgraph.NewNode(1, 361, 398)
			grid.TopLeft = geo.NewPoint(0, tc.gridY)
			grid.Label = &layoutgraph.Label{
				Text:     "grid",
				Width:    44,
				Height:   tc.titleH,
				Position: label.InsideTopCenter,
			}
			grid.Label.FixPosition()
			g.AddNewNodeToContainer(nil, grid)

			child := layoutgraph.NewNode(2, 54, tc.childH)
			child.TopLeft = geo.NewPoint(153, tc.childY)
			g.AddNewNodeToContainer(grid, child)

			out := layoutgraph.NewNode(3, 69, tc.outH)
			out.TopLeft = geo.NewPoint(146, 0)
			g.AddNewNodeToContainer(nil, out)

			edge := g.Connect(out, child)
			if err := RouteEdges(context.Background(), g, []*layoutgraph.Edge{edge}); err != nil {
				t.Fatalf("RouteEdges failed: %v", err)
			}

			tl := grid.LabelTopLeft(grid.Label.Position, grid.Label.Width, grid.Label.Height)
			titleBox := geo.Box{TopLeft: tl, Width: grid.Label.Width, Height: grid.Label.Height}
			for i := 0; i+1 < len(edge.Points); i++ {
				if segmentIntersectsBox(edge.Points[i], edge.Points[i+1], &titleBox) {
					t.Fatalf("route intersected visible container title box %+v: pts=%+v", titleBox, edge.Points)
				}
			}
		})
	}
}
