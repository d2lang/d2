package d2talalayout

import (
	"context"
	"errors"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// The lower box blocks any whole-board vertical cut. There is nevertheless
// plenty of slack on the top row. A segment that runs in the opposite
// direction must impose the same constraints.
func TestCompactLocalLanes(t *testing.T) {
	t.Parallel()
	for _, reverse := range []bool{false, true} {
		g := layoutgraph.NewGraph()
		a := clearanceNode(g, 0, 0, 60, 60)
		b := clearanceNode(g, 360, 0, 60, 60)
		c := clearanceNode(g, 100, 112, 220, 60)
		if len(bandCuts(g, false)) != 0 {
			t.Fatal("fixture should block global cuts")
		}
		if reverse {
			a, b = b, a
		}
		e := g.Connect(a, b)
		e.Points = geo.Route{geo.NewPoint(60, 30), geo.NewPoint(360, 30)}
		if reverse {
			e.Points[0], e.Points[1] = e.Points[1], e.Points[0]
		}
		before := g.Area()
		moved, err := compactLocalLanes(t.Context(), g, nil)
		if err != nil || !moved || g.Area() >= before || e.Length() < 72 || e.Length() >= 300 || c.Width != 220 {
			t.Fatalf("bad compaction: %v %v %v", moved, err, e.Points)
		}
		if reverse {
			a, b = b, a
		}
		if a.TopLeft.X+a.Width != min(e.Points[0].X, e.Points[1].X) || b.TopLeft.X != max(e.Points[0].X, e.Points[1].X) || a.TopLeft.Y != b.TopLeft.Y || c.TopLeft.Y-a.TopLeft.Y < 112 {
			t.Fatal("lost attachment or row clearance")
		}
	}
}

func TestCompactLocalLanesPreserveCaptionAndRollback(t *testing.T) {
	t.Parallel()
	g, e := clearanceGraph()
	clearanceNode(g, 68, 0, 44, 20)
	e.Label = &layoutgraph.Label{Text: "keep", Width: 42, Height: 18, Position: label.InsideMiddleCenter}
	before, _ := bandGeometry(g)
	moved, err := compactLocalLanes(t.Context(), g, nil)
	if err != nil || moved {
		t.Fatalf("changed rigid path: %v %v", moved, err)
	}
	after, _ := bandGeometry(g)
	for i, a := range after {
		if a != before[i] {
			t.Fatal("failed trial leaked geometry")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := compactLocalLanes(ctx, g, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestCompactLocalLanesPreserveBalancedBends(t *testing.T) {
	t.Parallel()
	g, e := clearanceGraph()
	e.Points[1].X, e.Points[2].X = 100, 100
	clearanceNode(g, 20, 60, 46, 20)
	if err := compactLaneAxis(t.Context(), g, 0, nil); err != nil {
		t.Fatal(err)
	}
	p := e.Points
	if p[0].X+p[3].X != 2*p[1].X || p[1].X != p[2].X {
		t.Fatal("unbalanced a centered route")
	}
}

func TestCompactLocalLanesPreserveRoundedRow(t *testing.T) {
	t.Parallel()
	g := layoutgraph.NewGraph()
	a := clearanceNode(g, 0, 0, 80, 101)
	b := clearanceNode(g, 360, 17, 60, 66)
	c := clearanceNode(g, 360, 300, 60, 66)
	g.Connect(b, c).Points = geo.Route{{X: 390, Y: 83}, {X: 390, Y: 300}}
	if err := compactLaneAxis(t.Context(), g, 1, nil); err != nil {
		t.Fatal(err)
	}
	if groupCenter(a, 1)-groupCenter(b, 1) != .5 {
		t.Fatal("broke a shared row with odd and even heights")
	}
}
