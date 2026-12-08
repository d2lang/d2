package d2talalayout

import (
	"context"
	"errors"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func clearanceNode(g *layoutgraph.Graph, x, y, w, h float64) *layoutgraph.Node {
	n := layoutgraph.NewNode(layoutgraph.EntityID(len(g.Nodes)+1), w, h)
	n.TopLeft = geo.NewPoint(x, y)
	g.AddNodeUnchecked(n)
	return n
}

func clearanceGraph() (*layoutgraph.Graph, *layoutgraph.Edge) {
	g := layoutgraph.NewGraph()
	a := clearanceNode(g, -60, -30, 60, 60)
	b := clearanceNode(g, 200, 70, 60, 60)
	e := g.Connect(a, b)
	e.Points = []*geo.Point{geo.NewPoint(0, 0), geo.NewPoint(40, 0), geo.NewPoint(40, 100), geo.NewPoint(200, 100)}
	return g, e
}

func TestCenterRouteRuns(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		setup func(g *layoutgraph.Graph, e *layoutgraph.Edge)
		want  float64
	}{
		{"empty", nil, 100},
		{"wall", func(g *layoutgraph.Graph, e *layoutgraph.Edge) { clearanceNode(g, 140, 40, 50, 20) }, 70},
		{"corner beyond run", func(g *layoutgraph.Graph, e *layoutgraph.Edge) {
			e.Points[1].X, e.Points[2].X = 100, 100
			clearanceNode(g, 35, 106, 46, 30)
		}, 100},
		{"corner constrains movement", func(g *layoutgraph.Graph, e *layoutgraph.Edge) {
			clearanceNode(g, 109, 106, 30, 30)
		}, 40},
		{"crossing", func(g *layoutgraph.Graph, e *layoutgraph.Edge) {
			g.Connect(e.From, e.To).Points = []*geo.Point{geo.NewPoint(20, 50), geo.NewPoint(120, 50)}
		}, 70},
		{"large marker", func(g *layoutgraph.Graph, e *layoutgraph.Edge) {
			// At the midpoint 100 px remain, less than the 113 px this marker needs.
			e.Style.StrokeWidth = &layoutgraph.StyleScalar{Value: "12"}
			e.TargetArrowhead = layoutgraph.Arrowhead("diamond")
		}, 40},
		{"back face", func(g *layoutgraph.Graph, e *layoutgraph.Edge) {
			n := clearanceNode(g, 65, 117, 45, 30)
			n.Is3D = true
		}, 40},
		{"blocked", func(g *layoutgraph.Graph, e *layoutgraph.Edge) { clearanceNode(g, 65, 40, 20, 20) }, 40},
		{"caption", func(g *layoutgraph.Graph, e *layoutgraph.Edge) {
			n := clearanceNode(g, 110, -150, 40, 160)
			n.Label = &layoutgraph.Label{Text: "obstacle", Width: 120, Height: 20, Position: label.OutsideBottomCenter}
		}, 40},
		{"decorated", func(g *layoutgraph.Graph, e *layoutgraph.Edge) { e.KeepExplicit = true }, 40},
		{"curve", func(g *layoutgraph.Graph, e *layoutgraph.Edge) { e.IsCurve = true }, 40},
		{"return", func(g *layoutgraph.Graph, e *layoutgraph.Edge) { e.Points[3].X = 0 }, 40},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g, e := clearanceGraph()
			if tc.setup != nil {
				tc.setup(g, e)
			}
			start, end, oldX := *e.SourcePort(), *e.TargetPort(), e.Points[1].X
			changed, err := centerRouteRuns(t.Context(), g)
			if err != nil || changed != (tc.want != oldX) {
				t.Fatalf("changed=%v err=%v", changed, err)
			}
			if *e.SourcePort() != start || *e.TargetPort() != end || len(e.Points) != 4 || *e.Points[1] != (geo.Point{X: tc.want, Y: 0}) || *e.Points[2] != (geo.Point{X: tc.want, Y: 100}) {
				t.Fatalf("unexpected geometry: %v", geo.Points(e.Points).ToString())
			}
		})
	}
}

func TestCenterRouteRunsSharedTrunk(t *testing.T) {
	t.Parallel()
	g, e := clearanceGraph()
	other := g.Connect(e.From, clearanceNode(g, 200, -130, 60, 60))
	other.Points = []*geo.Point{e.Points[0], e.Points[1], geo.NewPoint(40, -100), geo.NewPoint(200, -100)}
	for _, n := range g.Nodes {
		n.TopLeft.Transpose()
		n.Width, n.Height = n.Height, n.Width
	}
	for _, edge := range g.Edges {
		for i, p := range edge.Points {
			edge.Points[i] = geo.NewPoint(p.Y, p.X)
		}
	}
	// A decorated branch anchors the entire trunk.
	other.SourceArrowheadLabel = &layoutgraph.Label{Text: "parent", Width: 20, Height: 10}
	if changed, err := centerRouteRuns(t.Context(), g); err != nil || changed {
		t.Fatalf("split shared trunk: %v, %v", changed, err)
	}
	other.SourceArrowheadLabel = nil
	if changed, err := centerRouteRuns(t.Context(), g); err != nil || !changed {
		t.Fatalf("unchanged shared trunk: %v, %v", changed, err)
	}
	for _, edge := range g.Edges {
		if edge.Points[1].Y != 100 || edge.Points[2].Y != 100 {
			t.Fatalf("expected centered horizontal trunk: %v", geo.Points(edge.Points).ToString())
		}
	}
}

func TestCenterRouteRunsCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	g, _ := clearanceGraph()
	if changed, err := centerRouteRuns(ctx, g); changed || !errors.Is(err, context.Canceled) {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
}

func TestCenterRouteRunsAdjacentMoves(t *testing.T) {
	g, e := clearanceGraph()
	e.To.TopLeft = geo.NewPoint(170, 300)
	e.Points = append(e.Points, geo.NewPoint(200, 300))
	// Centering the vertical run changes the horizontal run's span. The
	// horizontal move must not use its old list of obstacles or shared peers.
	changed, err := centerRouteRuns(t.Context(), g)
	if err != nil || !changed || e.Points[2].X != 100 || e.Points[2].Y != 100 || e.Points[3].Y != 100 {
		t.Fatalf("changed=%v err=%v route=%v", changed, err, geo.Points(e.Points).ToString())
	}
}

func TestCenterRouteRunsNearApproaches(t *testing.T) {
	for _, side := range []string{"left", "right", "shared", "aligned but separated"} {
		t.Run(side, func(t *testing.T) {
			g, e := clearanceGraph()
			other := g.Connect(e.From, e.To)
			switch side {
			case "left":
				other.Points = []*geo.Point{geo.NewPoint(5, 10), geo.NewPoint(195, 10)}
			case "right":
				e.Points[1].X = 160
				e.Points[2].X = 160
				other.Points = []*geo.Point{geo.NewPoint(5, 90), geo.NewPoint(195, 90)}
			case "shared":
				other.Points = []*geo.Point{geo.NewPoint(0, 10), geo.NewPoint(40, 10), geo.NewPoint(40, 90), geo.NewPoint(200, 90)}
			case "aligned but separated":
				other.Points = []*geo.Point{geo.NewPoint(65, 0), geo.NewPoint(190, 0)}
			}
			if changed, err := centerRouteRuns(t.Context(), g); changed || err != nil {
				t.Fatalf("moved near a conflicting approach: %v, %v", changed, err)
			}
		})
	}
}
