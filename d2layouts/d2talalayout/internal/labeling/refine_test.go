package labeling

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

func refinementLabelBox(edge *layoutgraph.Edge) *layoutgraph.Node {
	box := &layoutgraph.Node{Box: geo.Box{TopLeft: edge.LabelTopLeft(edge.Label.Position, edge.Label.Width, edge.Label.Height), Width: edge.Label.Width, Height: edge.Label.Height}}
	box.SetShape(shape.SQUARE_TYPE)
	return box
}

func TestSharedSegmentsPreserveExclusiveGaps(t *testing.T) {
	for _, vertical := range []bool{false, true} {
		for _, reverse := range []bool{false, true} {
			var edges []*layoutgraph.Edge
			for _, interval := range [][2]float64{{0, 100}, {10, 20}, {30, 40}, {50, 50}} {
				a, b := geo.NewPoint(interval[0], 0), geo.NewPoint(interval[1], 0)
				if vertical {
					a.X, a.Y = a.Y, a.X
					b.X, b.Y = b.Y, b.X
				}
				if reverse {
					a, b = b, a
				}
				edge := layoutgraph.NewEdge(nil, nil)
				edge.Points = []*geo.Point{a, b}
				edges = append(edges, edge)
			}
			segments, err := findSharedSegmentsChecked(edges, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(segments) != 2 {
				t.Fatalf("vertical=%v reverse=%v shared spans=%v, want exactly[10,20] and[30,40]", vertical, reverse, segments)
			}
			coordinate := func(p *geo.Point) float64 {
				if vertical {
					return p.Y
				}
				return p.X
			}
			if coordinate(segments[0].Start) != 10 || coordinate(segments[0].End) != 20 || coordinate(segments[1].Start) != 30 || coordinate(segments[1].End) != 40 {
				t.Fatalf("exclusive20..30gap incorrectly marked shared: %v", segments)
			}
		}
	}
}

func TestLabelPlacementPreservesFixedEdgeLabelsAndReservesTheirSpace(t *testing.T) {
	for _, selected := range []bool{false, true} {
		for _, position := range []label.Position{label.InsideMiddleCenter, label.OutsideTopCenter} {
			g := layoutgraph.NewGraph()
			a := g.AddNode(layoutgraph.NewNode(1, 40, 40))
			a.TopLeft = geo.NewPoint(0, 0)
			b := g.AddNode(layoutgraph.NewNode(2, 40, 40))
			b.TopLeft = geo.NewPoint(300, 0)
			fixed := g.Connect(a, b)
			fixed.Points = []*geo.Point{geo.NewPoint(40, 20), geo.NewPoint(300, 20)}
			fixed.Label = &layoutgraph.Label{Text: "fixed", Position: position, Width: 80, Height: 20}
			fixed.Label.FixPosition()
			fixed.LabelPercentage = 0.25
			movable := g.Connect(a, b)
			movable.Points = append([]*geo.Point(nil), fixed.Points...)
			movable.Label = &layoutgraph.Label{Text: "automatic", Position: label.Unset, Width: 80, Height: 20}
			original := fixed.Label
			var err error
			if selected {
				err = PlaceNewEdges(context.Background(), g, g.Edges)
			} else {
				err = Place(context.Background(), g)
			}
			if err != nil {
				t.Fatal(err)
			}
			if fixed.Label != original || fixed.Label.Position != position || fixed.LabelPercentage != 0.25 {
				t.Fatalf("selected=%v fixed label changed: position=%v percentage=%v", selected, fixed.Label.Position, fixed.LabelPercentage)
			}
			if a, b := refinementLabelBox(fixed), refinementLabelBox(movable); a.TopLeft.X < b.TopLeft.X+b.Width && b.TopLeft.X < a.TopLeft.X+a.Width && a.TopLeft.Y < b.TopLeft.Y+b.Height && b.TopLeft.Y < a.TopLeft.Y+a.Height {
				t.Fatalf("selected=%v automatic label occupied caller-fixed label rectangle", selected)
			}
		}
	}
}

func TestParallelLabelRepairKeepsCompletedPlacementWhenBudgetRunsOut(t *testing.T) {
	newGraph := func() *layoutgraph.Graph {
		graph := layoutgraph.NewGraph()
		a := graph.AddNode(layoutgraph.NewNode(1, 180, 160))
		b := graph.AddNode(layoutgraph.NewNode(2, 180, 160))
		wallLeft := graph.AddNode(layoutgraph.NewNode(3, 130, 159))
		wallRight := graph.AddNode(layoutgraph.NewNode(4, 130, 159))
		a.TopLeft = geo.NewPoint(0, 0)
		b.TopLeft = geo.NewPoint(0, 319)
		wallLeft.TopLeft = geo.NewPoint(-100, 160)
		wallRight.TopLeft = geo.NewPoint(150, 160)
		for i, x := range []float64{40, 140} {
			edge := graph.Connect(a, b)
			edge.ID = layoutgraph.EntityID(10 + i)
			edge.Points = []*geo.Point{geo.NewPoint(x, 160), geo.NewPoint(x, 319)}
			edge.Label = &layoutgraph.Label{Text: "four lines", Width: 80, Height: 69, Position: label.Unset}
		}
		return graph
	}
	// Measure mandatory placement on the same routes so the test can interrupt
	// the optional search without tying the budget to a particular work count.
	graph := newGraph()
	guard, err := newLabelPlacementWorkGuard(t.Context(), "test", maxLabelPlacementWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	edges, err := sortLabelPlacementEdges(graph.Edges, guard)
	if err != nil {
		t.Fatal(err)
	}
	var obstacles []*layoutgraph.Node
	var greedy []edgeLabelLocation
	hasCollision := false
	for _, edge := range edges {
		if err := guard.step(); err != nil {
			t.Fatal(err)
		}
		best, err := findBestEdgeLabelPosition(edge, graph, obstacles, nil, nil, nil, nil, guard)
		if err != nil {
			t.Fatal(err)
		}
		obstacles = append(obstacles, best.box)
		greedy = append(greedy, best.edgeLabelLocation)
		hasCollision = hasCollision || best.conflicts != 0
	}
	if !hasCollision {
		t.Fatal("fixture must require moving an earlier label")
	}
	limited := newGraph()
	limitedGuard, err := newLabelPlacementWorkGuard(t.Context(), "test", guard.used+10)
	if err != nil {
		t.Fatal(err)
	}
	if err := placeMovableEdgeLabels(limited, limited.Edges, nil, nil, nil, limitedGuard, nil); err != nil {
		t.Fatal(err)
	}
	for i, edge := range limited.Edges {
		if got := locationOf(edge); got != greedy[i] {
			t.Errorf("edge %d changed to %+v during abandoned repair, want %+v", i, got, greedy[i])
		}
	}
	// With room for repair, the incremental router also clears each label.
	rerouted := newGraph()
	if err := PlaceNewEdges(t.Context(), rerouted, rerouted.Edges); err != nil {
		t.Fatal(err)
	}
	obstacles = append(obstacles[:0], rerouted.Nodes...)
	for _, edge := range rerouted.Edges {
		box := refinementLabelBox(edge)
		for _, obstacle := range obstacles {
			if box.DoesOverlapExact(obstacle) {
				t.Fatalf("rerouted edge %d label overlaps obstacle at %v", edge.ID, *obstacle.TopLeft)
			}
		}
		obstacles = append(obstacles, box)
	}
}

func TestEdgeLabelExactWireOverlapsCountAsConflicts(t *testing.T) {
	t.Run("prefers wire-free container border over position sliced by unrelated wires", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		// Container right wall at x=110 forces any 90px label to the right of x=70
		// above y=120 to straddle the container border (ancestorOverlaps.exact == 1,
		// edgeExactConflicts == 0). Below y=120 it clears the container (ancestor == 0)
		// but is sliced by w1 and w2 (edgeExactConflicts == 2). Without edgeExactConflicts
		// in Tier-1 conflicts, the wire-sliced spot below y=120 would win with conflicts==0.
		container := g.AddNode(layoutgraph.NewNode(1, 110, 120))
		container.TopLeft = geo.NewPoint(0, 0)
		container.SetContainer(true)
		a := layoutgraph.NewNode(2, 60, 40)
		a.TopLeft = geo.NewPoint(40, 50)
		g.AddNewNodeToContainer(container, a)
		b := g.AddNode(layoutgraph.NewNode(3, 60, 40))
		b.TopLeft = geo.NewPoint(40, 260)
		u := g.AddNode(layoutgraph.NewNode(4, 40, 40))
		u.TopLeft = geo.NewPoint(180, 120)
		v := g.AddNode(layoutgraph.NewNode(5, 40, 40))
		v.TopLeft = geo.NewPoint(180, 260)
		leftWall := g.AddNode(layoutgraph.NewNode(6, 65, 170))
		leftWall.TopLeft = geo.NewPoint(0, 90)

		e := g.Connect(a, b)
		e.Points = []*geo.Point{geo.NewPoint(70, 90), geo.NewPoint(70, 260)}
		e.Label = &layoutgraph.Label{Text: "payload", Width: 90, Height: 24, Position: label.Unset}

		// Two unrelated wires slicing vertically through the right side below the container.
		w1 := g.Connect(u, v)
		w1.Points = []*geo.Point{geo.NewPoint(100, 120), geo.NewPoint(100, 260)}
		w2 := g.Connect(u, v)
		w2.Points = []*geo.Point{geo.NewPoint(120, 120), geo.NewPoint(120, 260)}

		if err := Place(context.Background(), g); err != nil {
			t.Fatal(err)
		}
		box := refinementLabelBox(e)
		for _, solid := range []*layoutgraph.Node{a, b, leftWall} {
			if box.DoesOverlapExact(solid) {
				t.Fatalf("label placed at %v (pct=%.2f, box=%+v) overlapped solid shape %d",
					e.Label.Position, e.LabelPercentage, box.Box, solid.ID)
			}
		}
		for _, w := range []*layoutgraph.Edge{w1, w2} {
			if box.OverlapsLine(w.Points[0], w.Points[1], 0) {
				t.Fatalf("label placed at %v (pct=%.2f, box=%+v) sliced by unrelated wire %v->%v",
					e.Label.Position, e.LabelPercentage, box.Box, w.Points[0], w.Points[1])
			}
		}
	})

	t.Run("invisible edge filtering and cluster/multi-segment stats", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		a := g.AddNode(layoutgraph.NewNode(1, 60, 40))
		a.TopLeft = geo.NewPoint(0, 100)
		b := g.AddNode(layoutgraph.NewNode(2, 60, 40))
		b.TopLeft = geo.NewPoint(240, 100)
		u := g.AddNode(layoutgraph.NewNode(3, 40, 40))
		u.TopLeft = geo.NewPoint(130, 0)
		v := g.AddNode(layoutgraph.NewNode(4, 40, 40))
		v.TopLeft = geo.NewPoint(130, 220)

		e := g.Connect(a, b)
		e.Points = []*geo.Point{geo.NewPoint(60, 120), geo.NewPoint(240, 120)}
		e.Label = &layoutgraph.Label{Text: "ok", Width: 40, Height: 18, Position: label.Unset}
		other := g.Connect(u, v)
		other.Points = []*geo.Point{geo.NewPoint(150, 40), geo.NewPoint(150, 220)}

		guard, err := newLabelPlacementWorkGuard(t.Context(), "test", maxLabelPlacementWorkUnits)
		if err != nil {
			t.Fatal(err)
		}
		fakeBox := &layoutgraph.Node{Box: geo.Box{TopLeft: geo.NewPoint(130, 111), Width: 40, Height: 18}}
		fakeBox.SetShape(shape.SQUARE_TYPE)

		// Positive control: visible other edge triggers all three counters.
		stats, err := edgeLabelEdgeOverlaps(fakeBox, e, layoutgraph.Edges{other}, label.PADDING, guard)
		if err != nil {
			t.Fatal(err)
		}
		if stats != (edgeOverlapStats{paddingOverlaps: 1, exactOverlaps: 1, exactConflicts: 1}) {
			t.Fatalf("visible control stats = %+v, want {1 1 1}", stats)
		}

		// Visible owner ignores invisible other edge.
		other.IsInvisible = true
		stats, err = edgeLabelEdgeOverlaps(fakeBox, e, layoutgraph.Edges{other}, label.PADDING, guard)
		if err != nil {
			t.Fatal(err)
		}
		if stats != (edgeOverlapStats{}) {
			t.Fatalf("expected visible owner to ignore invisible edge, got %+v", stats)
		}

		// Invisible owner still sees other invisible edges (for step/animation diagrams).
		e.IsInvisible = true
		stats, err = edgeLabelEdgeOverlaps(fakeBox, e, layoutgraph.Edges{other}, label.PADDING, guard)
		if err != nil {
			t.Fatal(err)
		}
		if stats.exactConflicts != 1 {
			t.Fatalf("expected invisible owner to count invisible edge conflict, got %+v", stats)
		}
		e.IsInvisible = false
		other.IsInvisible = false

		// Cluster-sibling doubles segment weights while keeping exactConflicts == 1,
		// and a 2-segment L-bend hitting the box twice counts exactConflicts == 1.
		cluster := &layoutgraph.Cluster{Nodes: []*layoutgraph.Node{a, u}}
		a.Cluster = cluster
		u.Cluster = cluster
		other.Points = []*geo.Point{geo.NewPoint(150, 40), geo.NewPoint(150, 120), geo.NewPoint(200, 120)}
		stats, err = edgeLabelEdgeOverlaps(fakeBox, e, layoutgraph.Edges{e, other}, label.PADDING, guard)
		if err != nil {
			t.Fatal(err)
		}
		// e (weight 1, 1 seg) + other (weight 2, 2 segs) => padding=5, exact=5, distinct exactConflicts=2.
		if stats != (edgeOverlapStats{paddingOverlaps: 5, exactOverlaps: 5, exactConflicts: 2}) {
			t.Fatalf("cluster+bend stats = %+v, want {5 5 2}", stats)
		}
	})

	t.Run("pair repair refuses to relocate blocker label onto unrelated wire", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		a := g.AddNode(layoutgraph.NewNode(1, 180, 160))
		b := g.AddNode(layoutgraph.NewNode(2, 180, 160))
		wallLeft := g.AddNode(layoutgraph.NewNode(3, 130, 159))
		wallRight := g.AddNode(layoutgraph.NewNode(4, 130, 159))
		a.TopLeft = geo.NewPoint(0, 0)
		b.TopLeft = geo.NewPoint(0, 319)
		wallLeft.TopLeft = geo.NewPoint(-100, 160)
		wallRight.TopLeft = geo.NewPoint(150, 160)

		e1 := g.Connect(a, b)
		e1.ID = 10
		e1.Points = []*geo.Point{geo.NewPoint(40, 160), geo.NewPoint(40, 319)}
		e1.Label = &layoutgraph.Label{Text: "first", Width: 80, Height: 69, Position: label.Unset}

		e2 := g.Connect(a, b)
		e2.ID = 11
		e2.Points = []*geo.Point{geo.NewPoint(140, 160), geo.NewPoint(140, 319)}
		e2.Label = &layoutgraph.Label{Text: "second", Width: 80, Height: 69, Position: label.Unset}

		// Horizontal wire at y=180 cuts across the top slot between x=40 and x=140.
		// Without edgeExactConflicts in alternatives, repair shifts e1 onto the wire
		// at the top so e2 can take the bottom. With the fix, neither e1 nor e2 may
		// relocate onto the wire.
		u := g.AddNode(layoutgraph.NewNode(5, 20, 20))
		v := g.AddNode(layoutgraph.NewNode(6, 20, 20))
		u.TopLeft = geo.NewPoint(-140, 170)
		v.TopLeft = geo.NewPoint(300, 170)
		wire := g.Connect(u, v)
		wire.ID = 12
		wire.Points = []*geo.Point{geo.NewPoint(-120, 180), geo.NewPoint(300, 180)}

		if err := PlaceNewEdges(t.Context(), g, []*layoutgraph.Edge{e1, e2}); err != nil {
			t.Fatal(err)
		}
		for _, edge := range []*layoutgraph.Edge{e1, e2} {
			box := refinementLabelBox(edge)
			if box.OverlapsLine(wire.Points[0], wire.Points[1], 0) {
				t.Fatalf("pair repair placed edge %d label onto unrelated wire: pos=%v pct=%.2f box=%+v",
					edge.ID, edge.Label.Position, edge.LabelPercentage, box.Box)
			}
		}
	})
}
