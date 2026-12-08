package d2talalayout

import (
	"context"
	"errors"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestCompactEmptyBandsPreservesTracks(t *testing.T) {
	t.Parallel()
	g := layoutgraph.NewGraph()
	node := func(x, y float64) *layoutgraph.Node {
		n := g.AddNode(layoutgraph.NewNode(layoutgraph.EntityID(len(g.Nodes)+1), 100, 60))
		n.TopLeft = geo.NewPoint(x, y)
		return n
	}
	a, b, c := node(0, 0), node(300, 200), node(300, 0)
	// One wire turns in the gap and the other crosses the entire gap.
	// Their attachment points are deliberately off center.
	e := g.Connect(a, b)
	e.Points = geo.Route{geo.NewPoint(100, 41), geo.NewPoint(200, 41), geo.NewPoint(200, 219), geo.NewPoint(300, 219)}
	f := g.Connect(a, c)
	f.Points = geo.Route{geo.NewPoint(100, 18), geo.NewPoint(300, 18)}
	if ok, err := compactEmptyBands(t.Context(), g); err != nil || !ok {
		t.Fatalf("compaction = %v, %v", ok, err)
	}
	if b.TopLeft.X != c.TopLeft.X || b.TopLeft.X >= 300 || b.TopLeft.Y >= 200 || b.Width != 100 || b.Height != 60 {
		t.Fatalf("lost alignment or failed to shrink both gaps: b=%v c=%v", b.Box, c.Box)
	}
	p := e.Points
	if p[1].X != p[2].X || 2*p[1].X != 100+b.TopLeft.X || p[1].Y != 41 || p[2].Y != b.TopLeft.Y+19 ||
		p[3].X != b.TopLeft.X || p[3].Y != p[2].Y || f.TargetPort().X != c.TopLeft.X || f.TargetPort().Y != 18 {
		t.Fatalf("changed attachment or bend alignment: %v, %v", e.Points, f.Points)
	}
	if ok, err := compactEmptyBands(t.Context(), g); err != nil || ok {
		t.Fatalf("unnecessary second compaction: %v, %v", ok, err)
	}
}

func TestCompactEmptyBandsRejectsUnsafeCuts(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		setup func(*layoutgraph.Edge)
	}{
		{"wide markers", func(e *layoutgraph.Edge) {
			e.SourceArrowhead = "diamond"
			e.TargetArrowhead = "filled-diamond"
			e.Style.StrokeWidth = &layoutgraph.StyleScalar{Value: "6"}
		}},
		{"center label", func(e *layoutgraph.Edge) {
			e.Label = &layoutgraph.Label{Text: "keep space", Position: label.OutsideTopCenter, Width: 76, Height: 20}
		}},
		{"diagonal", func(e *layoutgraph.Edge) { e.SourcePort().Y++ }},
		{"spanning box", func(e *layoutgraph.Edge) {
			frame := e.From.Graph.AddNode(layoutgraph.NewNode(3, 425, 180))
			frame.TopLeft = geo.NewPoint(-60, -60)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := layoutgraph.NewGraph()
			a := g.AddNode(layoutgraph.NewNode(1, 100, 60))
			b := g.AddNode(layoutgraph.NewNode(2, 100, 60))
			a.TopLeft = geo.NewPoint(0, 0)
			b.TopLeft = geo.NewPoint(205, 0)
			e := g.Connect(a, b)
			e.Points = geo.Route{geo.NewPoint(100, 30), geo.NewPoint(205, 30)}
			tc.setup(e)
			from, to := *e.SourcePort(), *e.TargetPort()
			if ok, err := compactEmptyBands(t.Context(), g); err != nil || ok {
				t.Fatalf("unsafe compaction = %v, %v", ok, err)
			}
			if *e.SourcePort() != from || *e.TargetPort() != to || b.TopLeft.X != 205 {
				t.Fatal("rejected trial moved the original geometry")
			}
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if ok, err := compactEmptyBands(ctx, layoutgraph.NewGraph()); ok || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled compaction = %v, %v", ok, err)
	}
}

func TestCompactEmptyBandsBacksOffForMarkers(t *testing.T) {
	g := layoutgraph.NewGraph()
	a := g.AddNode(layoutgraph.NewNode(1, 100, 60))
	b := g.AddNode(layoutgraph.NewNode(2, 100, 60))
	a.TopLeft = geo.NewPoint(0, 0)
	b.TopLeft = geo.NewPoint(250, 0)
	e := g.Connect(a, b)
	e.Points = geo.Route{geo.NewPoint(100, 30), geo.NewPoint(250, 30)}
	e.SourceArrowhead, e.TargetArrowhead = "diamond", "filled-diamond"
	e.Style.StrokeWidth = &layoutgraph.StyleScalar{Value: "6"}
	// Two 44px heads and a visible shaft cannot fit the 76px full cut
	// or the 94px three-quarter trial. The half cut leaves 113px.
	if ok, err := compactEmptyBands(t.Context(), g); err != nil || !ok {
		t.Fatalf("compaction = %v, %v", ok, err)
	}
	if length := e.TargetPort().X - e.SourcePort().X; length != 113 || e.TargetPort().X != b.TopLeft.X {
		t.Fatalf("expected 113px between the two nodes, got %v", length)
	}
}

// A route label is positioned by distance along the entire polyline, so a
// cut across even a distant segment could carry it around the next bend.
func TestCompactEmptyBandsMovesLabeledRouteTogether(t *testing.T) {
	t.Parallel()
	g := layoutgraph.NewGraph()
	a := g.AddNode(layoutgraph.NewNode(1, 100, 60))
	b := g.AddNode(layoutgraph.NewNode(2, 100, 60))
	c := g.AddNode(layoutgraph.NewNode(3, 100, 60))
	a.TopLeft, b.TopLeft, c.TopLeft = geo.NewPoint(0, 0), geo.NewPoint(300, 0), geo.NewPoint(650, 200)
	g.Connect(a, b).Points = geo.Route{geo.NewPoint(100, 30), geo.NewPoint(300, 30)}
	e := g.Connect(b, c)
	e.Points = geo.Route{geo.NewPoint(400, 30), geo.NewPoint(550, 30), geo.NewPoint(550, 230), geo.NewPoint(650, 230)}
	e.Label = &layoutgraph.Label{Text: "reads", Width: 42, Height: 20, Position: label.OutsideTopCenter}
	before := e.RenderedLabelTopLeft()
	if ok, err := compactEmptyBands(t.Context(), g); err != nil || !ok {
		t.Fatalf("compaction = %v, %v", ok, err)
	}
	dx := b.TopLeft.X - 300
	after := e.RenderedLabelTopLeft()
	if dx >= 0 || c.TopLeft.X-650 != dx || c.TopLeft.Y != 200 || e.Points[1].X-550 != dx || e.Points[2].Y != 230 ||
		after.X-before.X != dx || after.Y != before.Y {
		t.Fatalf("route did not translate with label: shift=%g, points=%v, label %v to %v", dx, e.Points, before, after)
	}
}
