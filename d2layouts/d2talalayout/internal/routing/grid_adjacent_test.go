package routing

import (
	"context"
	"errors"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func adjacentCells() *layoutgraph.Graph {
	g := layoutgraph.NewGraph()
	cell := func(x, y, w, h float64) *layoutgraph.Node {
		n := layoutgraph.NewNode(layoutgraph.EntityID(len(g.Nodes)+1), w, h)
		n.TopLeft = geo.NewPoint(x, y)
		n.GridCell = true
		g.AddNewNodeToContainer(nil, n)
		return n
	}
	// A hole at lower left. Deliberately put the right cell first.
	b := cell(150.5, -10, 72, 64)
	a := cell(-20, -10, 100.5, 64)
	c := cell(150.5, 140, 72, 88)
	for _, e := range (layoutgraph.Edges{g.Connect(b, a), g.Connect(a, b), g.Connect(c, b)}) {
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
		e.Label = &layoutgraph.Label{Text: "ack", Width: 32, Height: 16}
	}
	return g
}

func TestGridAdjacentPaths(t *testing.T) {
	g := adjacentCells()
	// No visibility graph budget. Exercise tracing and label placement.
	if err := routeEdgesWithBudgets(t.Context(), g, g.Edges, ovgBuildLimits{}, maxRouteStageWorkUnits); err != nil {
		t.Fatal(err)
	}
	for i, want := range [][]float64{{150.5, 6, 80.5, 6}, {80.5, 38, 150.5, 38}, {186.5, 140, 186.5, 54}} {
		e := g.Edges[i]
		if len(e.Points) != 2 || e.Label.Position == label.Unset {
			t.Fatalf("missing path or caption on %d", i)
		}
		for j, p := range e.Points {
			if p.X != want[2*j] || p.Y != want[2*j+1] {
				t.Fatalf("edge %d point %d = %+v, want %v", i, j, *p, want)
			}
		}
	}
}

func TestGridAdjacentFallback(t *testing.T) {
	for _, problem := range []string{"partial", "touch", "overlap", "span", "same slot", "skip", "diagonal", "small gap", "caption", "locked", "fixed", "wide marker", "thick border", "loop", "budget"} {
		t.Run(problem, func(t *testing.T) {
			g := adjacentCells()
			a, b, c := g.Nodes[1], g.Nodes[0], g.Nodes[2]
			guard, err := newRouteWorkGuard(t.Context(), "grid", maxRouteStageWorkUnits)
			if err != nil {
				t.Fatal(err)
			}
			edges := g.Edges
			switch problem {
			case "partial":
				edges = edges[:2]
			case "touch":
				c.TopLeft.Y = b.TopLeft.Y + b.Height
			case "overlap":
				c.TopLeft.Y = 50
			case "span":
				c.Width += 20
			case "same slot":
				*c.TopLeft = *a.TopLeft
			case "skip":
				n := layoutgraph.NewNode(4, 16, 64)
				n.GridCell = true
				n.TopLeft = geo.NewPoint(100, -10)
				g.AddNewNodeToContainer(nil, n)
			case "diagonal":
				edges = append(edges, g.Connect(a, c))
			case "small gap":
				c.TopLeft.Y = 60
			case "caption":
				a.Label = &layoutgraph.Label{Text: "outside", Position: label.OutsideTopCenter}
			case "locked":
				edges[2].Label.FixPosition()
			case "fixed":
				edges[1].KeepExplicit = true
			case "wide marker":
				edges[1].Style.StrokeWidth = &layoutgraph.StyleScalar{Value: "10"}
			case "thick border":
				// Enough room for a marker before the borders are painted.
				c.TopLeft.Y = 71
				c.GridBorder = 7.5
			case "loop":
				edges = append(edges, g.Connect(c, c))
			case "budget":
				guard.limit = 3
			}
			g.Edges[0].Points = routeWithSpareCapacity()
			snap := captureExactRouteTest(g.Edges[0])
			ok, err := tryAdjacentGridRoutes(g, edges, guard)
			if ok || (problem == "budget" && !errors.Is(err, errRouteStageWorkLimit)) || (problem != "budget" && err != nil) {
				t.Fatalf("unexpected shortcut %v: %v", ok, err)
			}
			snap.assertRestored(t)
			for _, e := range edges[1:] {
				if len(e.Points) != 0 {
					t.Fatal("changed a route before declining the selection")
				}
			}
		})
	}
}

func TestGridAdjacentCancel(t *testing.T) {
	g := adjacentCells()
	size := g.CellSize
	ctx := &cancelWhenEdgeIsRouted{Context: context.Background(), edge: g.Edges[0]}
	if err := RouteEdges(ctx, g, g.Edges); !errors.Is(err, context.Canceled) || !ctx.observed {
		t.Fatalf("expected cancellation during placement, got %v", err)
	}
	if g.CellSize != size {
		t.Fatal("cell size changed on cancellation")
	}
	for _, e := range g.Edges {
		if len(e.Points) != 0 || e.Label.Position != label.Unset || e.LabelPercentage != 0 {
			t.Fatal("partial grid layout after cancellation")
		}
	}
}

// Check the same set just below and above the indexing threshold. A
// reversed inner caption trades places with a bare outer connection.
func TestGridDuplicateOrder(t *testing.T) {
	for _, size := range []int{3, 31, 32, 64} {
		g := layoutgraph.NewGraph()
		cell := func(x, y float64) *layoutgraph.Node {
			n := layoutgraph.NewNode(layoutgraph.EntityID(len(g.Nodes)+1), 64, 64)
			n.TopLeft = geo.NewPoint(x, y)
			g.AddNewNodeToContainer(nil, n)
			return n
		}
		a, b := cell(0, 0), cell(164, 0)
		// Duplicate selection depends on endpoint identity, even if IDs tie.
		b.ID = a.ID
		first, inner, last := g.Connect(a, b), g.Connect(b, a), g.Connect(a, b)
		inner.Label = &layoutgraph.Label{Text: "sync", Width: 32, Height: 16}
		first.Points = shortcutTestPoints(64, 12, 164, 12)
		inner.Points = shortcutTestPoints(164, 32, 64, 32)
		last.Points = shortcutTestPoints(64, 52, 164, 52)
		for i := 3; i < size; i++ {
			y := 100 * float64(i)
			e := g.Connect(cell(0, y), cell(164, y))
			e.Points = shortcutTestPoints(64, y+32, 164, y+32)
		}
		guard, err := newRouteWorkGuard(t.Context(), "grid", maxRouteStageWorkUnits)
		if err != nil {
			t.Fatal(err)
		}
		if err := reorderDuplicatesInEdgesGuarded(g.Edges, guard); err != nil {
			t.Fatal(err)
		}
		for _, p := range inner.Points {
			if p.Y != 52 {
				t.Fatalf("%d edges: caption stayed at %v", size, p)
			}
		}
		if inner.Points[0].X != 164 || last.Points[0].X != 64 || last.Points[0].Y != 32 || first.Points[0].Y != 12 {
			t.Fatalf("%d edges: changed direction or wrong lane", size)
		}
	}
}

func TestAdjacentFittedPair(t *testing.T) {
	g := layoutgraph.NewGraph()
	a, b := layoutgraph.NewNode(1, 60, 60), layoutgraph.NewNode(2, 60, 60)
	a.TopLeft, b.TopLeft = geo.NewPoint(14, 0), geo.NewPoint(0, 160)
	a.GridCell, b.GridCell = true, true
	g.AddNewNodeToContainer(nil, b)
	g.AddNewNodeToContainer(nil, a)
	for _, e := range (layoutgraph.Edges{g.Connect(a, b), g.Connect(b, a), g.Connect(a, b)}) {
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
		e.Label = &layoutgraph.Label{Text: "send events", Width: 80, Height: 16}
	}

	// Staggered cells with wide captions need an outside turn. Route
	// them together without allocating a visibility graph.
	if err := routeEdgesWithBudgets(t.Context(), g, g.Edges, ovgBuildLimits{}, maxRouteStageWorkUnits); err != nil {
		t.Fatal(err)
	}
	turns := 0
	for _, e := range g.Edges {
		if len(e.Points) == 4 {
			turns++
		} else if len(e.Points) != 2 {
			t.Fatalf("unexpected path: %v", e.Points)
		}
		if e.Label.Position == label.Unset {
			t.Fatal("missing caption")
		}
	}
	if turns != 1 {
		t.Errorf("got %d outside turns, want one", turns)
	}
}
