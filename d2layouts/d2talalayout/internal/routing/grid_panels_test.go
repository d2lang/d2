package routing

import (
	"context"
	"errors"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func linkedGridPanels() *layoutgraph.Graph {
	g := layoutgraph.NewGraph()
	add := func(parent *layoutgraph.Node, x, y, w, h float64) *layoutgraph.Node {
		n := layoutgraph.NewNode(layoutgraph.EntityID(len(g.Nodes)+1), w, h)
		n.TopLeft = geo.NewPoint(x, y)
		n.GridCell = true
		g.AddNewNodeToContainer(parent, n)
		return n
	}
	var prev *layoutgraph.Node
	for i := 0; i < 3; i++ {
		x := float64(i * 300)
		frame := add(nil, x, 0, 240, 200)
		frame.GridFrame = true
		a := add(frame, x+40, 40, 60, 40)
		add(frame, x+140, 40, 60, 40)
		add(frame, x+40, 120, 60, 40)
		add(frame, x+140, 120, 60, 40)
		if prev != nil {
			e := g.Connect(prev, a)
			e.TargetArrowhead = layoutgraph.TriangleArrowhead
			e.Label = &layoutgraph.Label{Text: "sync", Position: label.Unset, Width: 34, Height: 20}
			e.ID = layoutgraph.EntityID(100 + i)
		}
		prev = a
	}
	return g
}

func TestGridPanelPaths(t *testing.T) {
	g := linkedGridPanels()
	guard, err := newRouteWorkGuard(t.Context(), "grid", maxRouteStageWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := tryGridPanelRoutes(g, g.Edges, guard); err != nil || !ok {
		t.Fatalf("clear corridor: %v %v", ok, err)
	}
	for _, e := range g.Edges {
		if len(e.Points) != 4 || e.Points[1].Y != 100 || e.Points[2].Y != 100 {
			t.Fatalf("expected a turn along the gap: %v", e.Points)
		}
	}
	in, out := g.Edges[0].Points[3], g.Edges[1].Points[0]
	if out.X-in.X < fanMarkerPitch {
		t.Fatalf("shared face ports %v and %v", in, out)
	}
}

func TestGridPanelPathsFallBackTogether(t *testing.T) {
	for _, problem := range []string{"partial", "blocked", "heading", "offset", "decoration", "pinned", "budget"} {
		t.Run(problem, func(t *testing.T) {
			g := linkedGridPanels()
			edges := g.Edges
			last := edges[1]
			limit := uint64(maxRouteStageWorkUnits)
			switch problem {
			case "partial":
				edges = edges[:1]
			case "blocked":
				// A single cell in the last panel fills the available height.
				last.To.TopLeft.Y = 0
				last.To.Height = 200
			case "heading":
				last.To.Container.Label = &layoutgraph.Label{Text: "title", Position: label.InsideMiddleCenter, Width: 220, Height: 196}
			case "offset":
				last.To.TopLeft.Y += 10
			case "decoration":
				last.TargetArrowheadLabel = &layoutgraph.Label{Text: "1", Width: 12, Height: 18}
			case "pinned":
				last.Label.FixPosition()
			case "budget":
				limit = 100
			}
			g.Edges[0].Points = routeWithSpareCapacity()
			snap := captureExactRouteTest(g.Edges[0])
			lastSnap := captureExactRouteTest(last)
			guard, err := newRouteWorkGuard(t.Context(), "grid", limit)
			if err != nil {
				t.Fatal(err)
			}
			if ok, err := tryGridPanelRoutes(g, edges, guard); err != nil || ok {
				t.Fatalf("should have declined: %v %v", ok, err)
			}
			snap.assertRestored(t)
			lastSnap.assertRestored(t)
			if guard.used > limit/10 {
				t.Fatal("trial consumed reserved work")
			}
		})
	}
}

func TestGridPanelPathsRollbackOnCancel(t *testing.T) {
	g := linkedGridPanels()
	cellSize := g.CellSize
	ctx := &cancelWhenEdgeIsRouted{Context: context.Background(), edge: g.Edges[0]}
	if err := RouteEdges(ctx, g, g.Edges); !errors.Is(err, context.Canceled) || !ctx.observed {
		t.Fatalf("did not interrupt after routing: %v", err)
	}
	if g.CellSize != cellSize {
		t.Fatal("cell size changed on cancellation")
	}
	for _, e := range g.Edges {
		if len(e.Points) > 0 || e.Label.Position != label.Unset || e.LabelPercentage != 0 {
			t.Fatal("partial grid layout after cancellation")
		}
	}
}
