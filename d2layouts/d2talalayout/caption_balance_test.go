package d2talalayout

import (
	"context"
	"errors"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func captionBend() (*layoutgraph.Graph, *layoutgraph.Edge) {
	e := &layoutgraph.Edge{
		From: &layoutgraph.Node{}, To: &layoutgraph.Node{},
		Points: []*geo.Point{{X: 0, Y: 0}, {X: 200, Y: 0}, {X: 200, Y: 160}},
		Label:  &layoutgraph.Label{Text: "route", Width: 60, Height: 20, Position: label.OutsideTopCenter},
	}
	return &layoutgraph.Graph{Edges: []*layoutgraph.Edge{e}}, e
}

func TestBalanceCaptions(t *testing.T) {
	for _, vertical := range []bool{false, true} {
		g, e := captionBend()
		if vertical {
			e.Points = []*geo.Point{{X: 0, Y: 0}, {X: 160, Y: 0}, {X: 160, Y: 200}}
			e.Label.Position = label.OutsideBottomCenter
		}
		before := e.RenderedLabelTopLeft()
		changed, err := balanceCaptions(t.Context(), g)
		if err != nil || !changed {
			t.Fatalf("expected a centered caption, got changed=%v err=%v", changed, err)
		}
		after := e.RenderedLabelTopLeft()
		if vertical {
			if after.X != before.X || after.Y != 90 || e.Label.Position != label.UnlockedBottom {
				t.Fatalf("vertical caption moved from %v to %v", before, after)
			}
		} else if after.Y != before.Y || after.X != 70 || e.Label.Position != label.UnlockedTop {
			t.Fatalf("horizontal caption moved from %v to %v", before, after)
		}
		if changed, err := balanceCaptions(t.Context(), g); err != nil || changed {
			t.Fatalf("second pass changed=%v err=%v", changed, err)
		}
	}
}

func TestBalanceCaptionsKeepsConstrainedLabels(t *testing.T) {
	for name, setup := range map[string]func(*layoutgraph.Graph, *layoutgraph.Edge){
		"fixed":         func(_ *layoutgraph.Graph, e *layoutgraph.Edge) { e.Label.FixPosition() },
		"on the line":   func(_ *layoutgraph.Graph, e *layoutgraph.Edge) { e.Label.Position = label.InsideMiddleCenter },
		"short segment": func(_ *layoutgraph.Graph, e *layoutgraph.Edge) { e.Label.Width = 180 },
		"oversized marker": func(_ *layoutgraph.Graph, e *layoutgraph.Edge) {
			e.Points = geo.Route{geo.NewPoint(0, 0), geo.NewPoint(120, 0), geo.NewPoint(120, 80)}
			e.SourceArrowhead = "diamond"
			e.Style.StrokeWidth = &layoutgraph.StyleScalar{Value: "12"}
		},
		"nearby wire": func(g *layoutgraph.Graph, _ *layoutgraph.Edge) {
			g.Edges = append(g.Edges, &layoutgraph.Edge{Points: []*geo.Point{{X: 100, Y: -80}, {X: 100, Y: -30}}})
		},
		"container wall": func(g *layoutgraph.Graph, _ *layoutgraph.Edge) {
			n := &layoutgraph.Node{Box: *geo.NewBox(geo.NewPoint(95, -100), 220, 300)}
			n.SetContainer(true)
			g.Nodes = append(g.Nodes, n)
		},
		"different container": func(g *layoutgraph.Graph, _ *layoutgraph.Edge) {
			n := &layoutgraph.Node{Box: *geo.NewBox(geo.NewPoint(148, -100), 220, 300)}
			n.SetContainer(true)
			g.Nodes = append(g.Nodes, n)
		},
		"wide stroke": func(g *layoutgraph.Graph, e *layoutgraph.Edge) {
			// With a nominal 1.5px stroke the caption would clear this
			// node by 14px. The actual stroke moves it 4px closer.
			e.Style.StrokeWidth = &layoutgraph.StyleScalar{Value: "10"}
			g.Nodes = append(g.Nodes, &layoutgraph.Node{Box: *geo.NewBox(geo.NewPoint(75, -90), 50, 50)})
		},
		"other caption": func(g *layoutgraph.Graph, _ *layoutgraph.Edge) {
			g.Edges = append(g.Edges, &layoutgraph.Edge{
				Points: []*geo.Point{{X: 0, Y: -48}, {X: 200, Y: -48}},
				Label:  &layoutgraph.Label{Text: "other", Width: 40, Height: 20, Position: label.OutsideBottomCenter},
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			g, e := captionBend()
			setup(g, e)
			pos, pct := e.Label.Position, e.LabelPercentage
			if changed, err := balanceCaptions(t.Context(), g); err != nil || changed || pos != e.Label.Position || pct != e.LabelPercentage {
				t.Fatalf("caption was not preserved, changed=%v err=%v edge=%+v", changed, err, e)
			}
		})
	}
}

func TestBalanceCaptionsClearsWall(t *testing.T) {
	g, e := captionBend()
	// The old label covers the left wall at X=170. Centering on the
	// same run places it entirely in the open space to the left.
	n := &layoutgraph.Node{Box: *geo.NewBox(geo.NewPoint(170, -100), 220, 300)}
	n.SetContainer(true)
	g.Nodes = append(g.Nodes, n)
	if changed, err := balanceCaptions(t.Context(), g); err != nil || !changed || e.RenderedLabelTopLeft().X != 70 {
		t.Fatalf("expected the caption to clear the wall, changed=%v err=%v", changed, err)
	}
}

func TestBalanceCaptionsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	g, _ := captionBend()
	if changed, err := balanceCaptions(ctx, g); changed || !errors.Is(err, context.Canceled) {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
}
