package engine

import (
	"context"
	"math"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

func TestRerouteOccludedContainerTitles(t *testing.T) {
	buildOccludedGraph := func() (*layoutgraph.Graph, map[*layoutgraph.Node]bool, *layoutgraph.Node) {
		g := layoutgraph.NewGraph()
		outer := layoutgraph.NewNode(1, 520, 480)
		outer.TopLeft = geo.NewPoint(0, 120)
		g.AddNewNodeToContainer(nil, outer)

		portal := layoutgraph.NewNode(2, 218, 190)
		portal.TopLeft = geo.NewPoint(220, 180)
		portal.Label = &layoutgraph.Label{
			Text:     "ONLINE PORTALLLL",
			Width:    198,
			Height:   31,
			Position: label.InsideTopCenter,
		}
		g.AddNewNodeToContainer(outer, portal)

		ui := layoutgraph.NewNode(3, 60, 70)
		ui.TopLeft = geo.NewPoint(280, 240)
		g.AddNewNodeToContainer(portal, ui)

		// Include an untouched non-rectangular style.multiple cylinder whose edge
		// is ALREADY traced to its extruded top border (TopLeft.Y - 10).
		// Double-tracing would pull its target endpoint 10px inward to TopLeft.Y.
		srcCyl := layoutgraph.NewNode(5, 80, 50)
		srcCyl.TopLeft = geo.NewPoint(40, 180)
		g.AddNewNodeToContainer(outer, srcCyl)

		cyl := layoutgraph.NewNode(6, 100, 110)
		cyl.SetShape(shape.CYLINDER_TYPE)
		cyl.IsMultiple = true
		cyl.TopLeft = geo.NewPoint(30, 340)
		g.AddNewNodeToContainer(outer, cyl)

		user := layoutgraph.NewNode(4, 120, 60)
		user.TopLeft = geo.NewPoint(60, 0)
		g.AddNewNodeToContainer(nil, user)

		bottom := layoutgraph.NewNode(7, 120, 60)
		bottom.TopLeft = geo.NewPoint(250, 640)
		g.AddNewNodeToContainer(nil, bottom)

		eTop := g.Connect(user, ui)
		eTop.Points = []*geo.Point{geo.NewPoint(180, 30), geo.NewPoint(310, 30), geo.NewPoint(310, 240)}

		// Bottom edge crosses portal's bottom band so PlaceLabels cannot just
		// push the movable title to InsideBottomCenter without an occlusion.
		eBot := g.Connect(bottom, ui)
		eBot.Points = []*geo.Point{geo.NewPoint(310, 640), geo.NewPoint(310, 310)}

		_, dy := cyl.ModifierElementAdjustments()
		eCyl := g.Connect(srcCyl, cyl)
		eCyl.Points = []*geo.Point{geo.NewPoint(80, 230), geo.NewPoint(80, cyl.TopLeft.Y-dy)}

		// Include a curved edge to confirm IsCurve survives cloning.
		eCurve := g.Connect(user, srcCyl)
		eCurve.IsCurve = true
		eCurve.Points = []*geo.Point{geo.NewPoint(80, 60), geo.NewPoint(80, 180)}

		g.ComputeNodeSpacing()
		g.ComputeCellSize()
		return g, map[*layoutgraph.Node]bool{portal: true}, cyl
	}

	t.Run("clears occlusion without double-tracing multiple cylinder or clearing IsCurve", func(t *testing.T) {
		g, headers, cyl := buildOccludedGraph()
		_, dy := cyl.ModifierElementAdjustments()
		wantCylEndY := cyl.TopLeft.Y - dy

		beforeQ, err := quality.Inspect(t.Context(), g)
		if err != nil {
			t.Fatalf("before quality.Inspect error: %v", err)
		}
		if beforeQ.TextOcclusions == 0 {
			t.Fatalf("non-vacuous setup failed: expected TextOcclusions > 0, got 0")
		}

		got, err := rerouteOccludedContainerTitles(t.Context(), g, headers)
		if err != nil {
			t.Fatalf("rerouteOccludedContainerTitles error: %v", err)
		}
		if got == g {
			t.Fatalf("expected rerouteOccludedContainerTitles to accept improved trial graph")
		}
		afterQ, err := quality.Inspect(t.Context(), got)
		if err != nil {
			t.Fatalf("after quality.Inspect error: %v", err)
		}
		if afterQ.TextOcclusions != 0 {
			t.Fatalf("expected 0 TextOcclusions after reroute, got %d (route=%v)", afterQ.TextOcclusions, got.Edges[0].Points)
		}
		// Untouched cylinder edge must keep its extruded style.multiple target endpoint.
		gotCylEnd := got.Edges[2].Points[len(got.Edges[2].Points)-1]
		if math.Abs(gotCylEnd.Y-wantCylEndY) > 0.5 {
			t.Fatalf("untouched style.multiple cylinder endpoint pulled from %.1f to %.1f (double trace bug)", wantCylEndY, gotCylEnd.Y)
		}
		// Untouched curved edge must preserve IsCurve.
		if !got.Edges[3].IsCurve {
			t.Fatalf("expected IsCurve preserved on untouched curved edge")
		}
		// Original graph must remain untouched.
		if len(g.Edges[0].Points) != 3 {
			t.Fatalf("rerouteOccludedContainerTitles mutated input graph: %v", g.Edges[0].Points)
		}
	})

	t.Run("returns input unchanged when TextOcclusions is already 0", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		a := layoutgraph.NewNode(1, 80, 60)
		b := layoutgraph.NewNode(2, 80, 60)
		a.TopLeft = geo.NewPoint(0, 0)
		b.TopLeft = geo.NewPoint(0, 140)
		g.AddNewNodeToContainer(nil, a)
		g.AddNewNodeToContainer(nil, b)
		e := g.Connect(a, b)
		e.Points = []*geo.Point{geo.NewPoint(40, 60), geo.NewPoint(40, 140)}
		g.ComputeNodeSpacing()
		g.ComputeCellSize()

		got, err := rerouteOccludedContainerTitles(t.Context(), g, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got != g {
			t.Fatalf("expected early return of original graph when TextOcclusions == 0")
		}
	})

	t.Run("rejects trial when reroute introduces a new crossing", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		portal := layoutgraph.NewNode(2, 218, 190)
		portal.TopLeft = geo.NewPoint(220, 180)
		portal.Label = &layoutgraph.Label{
			Text:     "ONLINE PORTALLLL",
			Width:    198,
			Height:   31,
			Position: label.InsideTopCenter,
		}
		portal.Label.FixPosition()
		g.AddNewNodeToContainer(nil, portal)

		ui := layoutgraph.NewNode(3, 60, 70)
		ui.TopLeft = geo.NewPoint(280, 240)
		g.AddNewNodeToContainer(portal, ui)

		user := layoutgraph.NewNode(4, 120, 60)
		user.TopLeft = geo.NewPoint(250, 0)
		g.AddNewNodeToContainer(nil, user)

		eTop := g.Connect(user, ui)
		eTop.Points = []*geo.Point{geo.NewPoint(310, 60), geo.NewPoint(310, 240)}

		// Flank portal [220, 438] tightly on both sides at x=215 and x=443 so
		// original eTop at x=310 has 0 crossings while any exterior detour around
		// portal's full-width title must cross one of the flanking vertical wires.
		l1 := layoutgraph.NewNode(20, 20, 20)
		l2 := layoutgraph.NewNode(21, 20, 20)
		l1.TopLeft = geo.NewPoint(205, -40)
		l2.TopLeft = geo.NewPoint(205, 420)
		g.AddNewNodeToContainer(nil, l1)
		g.AddNewNodeToContainer(nil, l2)
		wireLeft := g.Connect(l1, l2)
		wireLeft.Points = []*geo.Point{geo.NewPoint(215, -20), geo.NewPoint(215, 420)}

		r1 := layoutgraph.NewNode(22, 20, 20)
		r2 := layoutgraph.NewNode(23, 20, 20)
		r1.TopLeft = geo.NewPoint(433, -40)
		r2.TopLeft = geo.NewPoint(433, 420)
		g.AddNewNodeToContainer(nil, r1)
		g.AddNewNodeToContainer(nil, r2)
		wireRight := g.Connect(r1, r2)
		wireRight.Points = []*geo.Point{geo.NewPoint(443, -20), geo.NewPoint(443, 420)}
		g.ComputeNodeSpacing()
		g.ComputeCellSize()

		beforeQ, err := quality.Inspect(t.Context(), g)
		if err != nil {
			t.Fatalf("before quality.Inspect error: %v", err)
		}
		if beforeQ.TextOcclusions == 0 || beforeQ.Crossings != 0 {
			t.Fatalf("non-vacuous setup failed: beforeQ=%+v", beforeQ)
		}
		got, err := rerouteOccludedContainerTitles(t.Context(), g, map[*layoutgraph.Node]bool{portal: true})
		if err != nil {
			t.Fatalf("rerouteOccludedContainerTitles error: %v", err)
		}
		if got != g {
			afterQ, _ := quality.Inspect(t.Context(), got)
			t.Fatalf("expected trial rejected when all exterior detours cross flanking wires; beforeQ=%+v afterQ=%+v pts=%v",
				beforeQ, afterQ, got.Edges[0].Points)
		}
	})

	t.Run("propagates context cancellation", func(t *testing.T) {
		g, headers, _ := buildOccludedGraph()
		canceled, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := rerouteOccludedContainerTitles(canceled, g, headers); err == nil {
			t.Fatalf("expected canceled context error, got nil")
		}
	})
}
