package quality

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestEvaluateInsideAndBorderIconsNoSelfOrAncestorPenalty(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		pos  label.Position
	}{
		{name: "inside-icon-in-nested-container", pos: label.InsideTopLeft},
		{name: "border-icon-in-nested-container", pos: label.BorderTopLeft},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := layoutgraph.NewGraph()
			outer := layoutgraph.NewNode(1, 300, 300)
			outer.TopLeft = geo.NewPoint(0, 0)
			g.AddNewNodeToContainer(nil, outer)

			child := layoutgraph.NewNode(2, 100, 100)
			child.TopLeft = geo.NewPoint(80, 80)
			child.Icon = &layoutgraph.Icon{Position: tc.pos}
			g.AddNewNodeToContainer(outer, child)

			score, _, err := EvaluateWithArea(context.Background(), g)
			if err != nil {
				t.Fatal(err)
			}
			if score != 0 {
				t.Fatalf("%s: EvaluateWithArea score = %.4f; want 0 (no self/ancestor icon overlap)", tc.name, score)
			}

			// Placing a sibling overlapping the icon box must incur an exact penalty >= 1.
			sib := layoutgraph.NewNode(3, 60, 60)
			iconSize := child.IconSize(tc.pos)
			iconTL := child.IconTopLeft(tc.pos, iconSize, iconSize)
			sib.TopLeft = iconTL.Copy()
			g.AddNewNodeToContainer(outer, sib)

			overlapScore, _, err := EvaluateWithArea(context.Background(), g)
			if err != nil {
				t.Fatal(err)
			}
			if overlapScore < 1.0 {
				t.Fatalf("%s: icon overlapping sibling scored %.4f; want >= 1.0", tc.name, overlapScore)
			}
		})
	}

	t.Run("border-label-no-self-penalty", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		outer := layoutgraph.NewNode(1, 300, 300)
		outer.TopLeft = geo.NewPoint(0, 0)
		g.AddNewNodeToContainer(nil, outer)

		child := layoutgraph.NewNode(2, 100, 100)
		child.TopLeft = geo.NewPoint(80, 80)
		child.Label = &layoutgraph.Label{Text: "title", Width: 40, Height: 16, Position: label.BorderTopCenter}
		g.AddNewNodeToContainer(outer, child)

		score, _, err := EvaluateWithArea(context.Background(), g)
		if err != nil {
			t.Fatal(err)
		}
		if score != 0 {
			t.Fatalf("border node label scored %.4f; want 0 (no self-overlap in exact or padded checks)", score)
		}
	})

	t.Run("unset-icon-position-ignored", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		node := layoutgraph.NewNode(1, 100, 100)
		node.TopLeft = geo.NewPoint(0, 0)
		node.Icon = &layoutgraph.Icon{Position: label.Unset}
		// Overlapping sibling at node.TopLeft would trigger if an unset icon were placed at box.TopLeft.
		sib := layoutgraph.NewNode(2, 40, 40)
		sib.TopLeft = geo.NewPoint(0, 0)
		g.AddNewNodeToContainer(nil, node)
		g.AddNewNodeToContainer(nil, sib)

		score, _, err := EvaluateWithArea(context.Background(), g)
		if err != nil {
			t.Fatal(err)
		}
		if score != 0 {
			t.Fatalf("unset icon scored %.4f; want 0", score)
		}
	})
}

func TestEvaluateLabelCollisionsGrowLinearlyWithoutCap(t *testing.T) {
	t.Parallel()

	build := func(stackCount int) *layoutgraph.Graph {
		g := layoutgraph.NewGraph()
		a := layoutgraph.NewNode(1, 40, 40)
		a.TopLeft = geo.NewPoint(0, 0)
		b := layoutgraph.NewNode(2, 40, 40)
		b.TopLeft = geo.NewPoint(400, 0)
		g.AddNewNodeToContainer(nil, a)
		g.AddNewNodeToContainer(nil, b)

		for i := range stackCount {
			e := g.Connect(a, b)
			e.ID = layoutgraph.EntityID(10 + i)
			y := 20.0 + float64(i)*2.0
			e.Points = []*geo.Point{geo.NewPoint(40, y), geo.NewPoint(400, y)}
			e.Label = &layoutgraph.Label{
				Text:     "dup",
				Width:    80,
				Height:   20,
				Position: label.UnlockedMiddle,
			}
			e.LabelPercentage = 0.5
		}
		return g
	}

	s1, _, err := EvaluateWithArea(context.Background(), build(1))
	if err != nil {
		t.Fatal(err)
	}
	s2, _, err := EvaluateWithArea(context.Background(), build(2))
	if err != nil {
		t.Fatal(err)
	}
	s3, _, err := EvaluateWithArea(context.Background(), build(3))
	if err != nil {
		t.Fatal(err)
	}

	if s2-s1 < 2.0 {
		t.Fatalf("2nd colliding label only increased score by %.4f (s1=%.4f s2=%.4f); want >= 2.0 (uncapped)", s2-s1, s1, s2)
	}
	if s3-s2 < 4.0 {
		t.Fatalf("3rd colliding label (2 new pairwise overlaps) only increased score by %.4f (s2=%.4f s3=%.4f); want >= 4.0", s3-s2, s2, s3)
	}
}

func TestEvaluateNearMissPaddingRemainsBoundedBelowOneCrossing(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	a := layoutgraph.NewNode(1, 40, 40)
	a.TopLeft = geo.NewPoint(0, 0)
	b := layoutgraph.NewNode(2, 40, 40)
	b.TopLeft = geo.NewPoint(300, 0)
	// Neighbor sits 4px away from edge labels: inside label.PADDING (5px),
	// but zero exact overlap.
	near1 := layoutgraph.NewNode(3, 40, 40)
	near1.TopLeft = geo.NewPoint(150, 34)
	near2 := layoutgraph.NewNode(4, 40, 40)
	near2.TopLeft = geo.NewPoint(150, 134)
	for _, n := range []*layoutgraph.Node{a, b, near1, near2} {
		g.AddNewNodeToContainer(nil, n)
	}

	for i, y := range []float64{20, 120} {
		e := g.Connect(a, b)
		e.ID = layoutgraph.EntityID(10 + i)
		e.Points = []*geo.Point{geo.NewPoint(40, y), geo.NewPoint(300, y)}
		e.Label = &layoutgraph.Label{
			Text:     "near",
			Width:    40,
			Height:   20,
			Position: label.UnlockedMiddle,
		}
		e.LabelPercentage = 0.5
	}

	score, _, err := EvaluateWithArea(context.Background(), g)
	if err != nil {
		t.Fatal(err)
	}
	if score <= 0 || score >= 1.0 {
		t.Fatalf("near-miss padding score = %.4f; want strictly in (0, 1) so padding never outweighs 1 crossing", score)
	}
}

func TestEvaluateSkipsInvisibleNodesAndEdges(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	a := layoutgraph.NewNode(1, 40, 40)
	a.TopLeft = geo.NewPoint(0, 0)
	b := layoutgraph.NewNode(2, 40, 40)
	b.TopLeft = geo.NewPoint(200, 0)
	ghost := layoutgraph.NewNode(3, 40, 40)
	ghost.TopLeft = geo.NewPoint(100, 0)
	ghost.IsInvisible = true
	ghost.Label = &layoutgraph.Label{Text: "ghost", Width: 80, Height: 20, Position: label.InsideMiddleCenter}
	for _, n := range []*layoutgraph.Node{a, b, ghost} {
		g.AddNewNodeToContainer(nil, n)
	}

	visible := g.Connect(a, b)
	visible.ID = 10
	visible.Points = []*geo.Point{geo.NewPoint(40, 20), geo.NewPoint(200, 20)}

	// Invisible multi-bend diagonal crossing edge with an overlapping label must contribute 0.
	inv := g.Connect(a, b)
	inv.ID = 11
	inv.IsInvisible = true
	inv.Points = []*geo.Point{
		geo.NewPoint(100, -40),
		geo.NewPoint(120, 60),
		geo.NewPoint(140, -20),
	}
	inv.Label = &layoutgraph.Label{Text: "hidden", Width: 80, Height: 20, Position: label.UnlockedMiddle}
	inv.LabelPercentage = 0.5

	score, _, err := EvaluateWithArea(context.Background(), g)
	if err != nil {
		t.Fatal(err)
	}
	if score != 0 {
		t.Fatalf("score with only invisible defects = %.4f; want 0", score)
	}
}

func TestFindSharedSegmentsDoesNotMergeDisjointIntervals(t *testing.T) {
	t.Parallel()

	e0 := &layoutgraph.Edge{Points: []*geo.Point{geo.NewPoint(0, 10), geo.NewPoint(100, 10)}}
	e1 := &layoutgraph.Edge{Points: []*geo.Point{geo.NewPoint(10, 10), geo.NewPoint(20, 10)}}
	e2 := &layoutgraph.Edge{Points: []*geo.Point{geo.NewPoint(50, 10), geo.NewPoint(60, 10)}}

	guard, err := limits.NewWorkGuard(context.Background(), "Evaluate", 10_000)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := findSharedSegments([]*layoutgraph.Edge{e0, e1, e2}, guard)
	if err != nil {
		t.Fatal(err)
	}
	if len(shared) != 2 {
		t.Fatalf("got %d shared segments %+v; want 2 disjoint intervals [10,20] and [50,60]", len(shared), shared)
	}
	if shared[0].Start.X != 10 || shared[0].End.X != 20 || shared[1].Start.X != 50 || shared[1].End.X != 60 {
		t.Fatalf("unexpected shared intervals: [%v..%v] and [%v..%v]; want [10..20] and [50..60]",
			shared[0].Start.X, shared[0].End.X, shared[1].Start.X, shared[1].End.X)
	}
}
