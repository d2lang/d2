package routing

import (
	"context"
	"errors"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// The obstacle index also stores labels and reserved corridors. Neither
// has an owner, including when both endpoints are root-level grid cells.
func TestGridParallelReservations(t *testing.T) {
	for _, tc := range []string{"clear", "body", "caption", "partial", "fixed", "crowded", "budget", "canceled"} {
		t.Run(tc, func(t *testing.T) {
			g := layoutgraph.NewGraph()
			cell := func(x, y float64) *layoutgraph.Node {
				n := layoutgraph.NewNode(layoutgraph.EntityID(len(g.Nodes)+1), 60, 60)
				n.TopLeft = geo.NewPoint(x, y)
				n.GridCell = true
				g.AddNewNodeToContainer(nil, n)
				return n
			}
			a, b := cell(0, 0), cell(160, 0)
			for _, e := range []*layoutgraph.Edge{g.Connect(a, b), g.Connect(b, a)} {
				e.TargetArrowhead = layoutgraph.TriangleArrowhead
				e.Points = shortcutTestPoints(60, 30, 160, 30)
				if e.From == b {
					e.Points[0], e.Points[1] = e.Points[1], e.Points[0]
				}
			}
			edges := g.Edges
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			guard, err := newRouteWorkGuard(ctx, "parallel", maxRouteStageWorkUnits)
			if err != nil {
				t.Fatal(err)
			}
			switch tc {
			case "body":
				cell(80, -2)
			case "caption":
				p := panelPlan{guard: guard, remaining: 1000}
				p.add(*geo.NewBox(geo.NewPoint(90, 8), 30, 20), nil)
				p.separate(a, b, edges)
			case "partial":
				edges = edges[:1]
			case "fixed":
				edges[1].KeepExplicit = true
			case "crowded":
				b.Height = 20
			case "budget":
				guard.limit = 32
			case "canceled":
				cancel()
			}
			if tc != "caption" {
				err = separateGridLinks(g, edges, guard)
			}
			if tc == "canceled" {
				if err == nil {
					err = guard.finish()
				}
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("lost cancellation: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for i, e := range g.Edges {
				if tc == "clear" {
					if e.Points[0].Y != float64(15+30*i) || e.Points[0].Y != e.Points[1].Y {
						t.Errorf("unexpected lane %d: %v", i, e.Points)
					}
				} else if e.Points[0].Y != 30 || e.Points[1].Y != 30 {
					t.Errorf("partial route change on %d: %v", i, e.Points)
				}
			}
		})
	}
}

func TestGridTurnReservations(t *testing.T) {
	for _, route := range []string{"diagonal", "bypass"} {
		for _, test := range []string{"clear", "fixed", "label", "partial", "obstacle", "budget"} {
			t.Run(route+"/"+test, func(t *testing.T) {
				g := layoutgraph.NewGraph()
				cell := func(x, y float64) *layoutgraph.Node {
					n := layoutgraph.NewNode(layoutgraph.EntityID(len(g.Nodes)+1), 80, 80)
					n.TopLeft = geo.NewPoint(x, y)
					n.GridCell = true
					g.AddNewNodeToContainer(nil, n)
					return n
				}
				a, b := cell(0, 0), cell(240, 0)
				if route == "diagonal" {
					b.TopLeft.Y = 240
				} else {
					cell(120, 0)
				}
				for _, e := range []*layoutgraph.Edge{g.Connect(a, b), g.Connect(b, a)} {
					e.TargetArrowhead = layoutgraph.TriangleArrowhead
					e.Points = shortcutTestPoints(40, 80, 40, 130, 280, 130, 280, b.TopLeft.Y)
					if e.From == b {
						e.Points[0], e.Points[1], e.Points[2], e.Points[3] = e.Points[3], e.Points[2], e.Points[1], e.Points[0]
					}
				}
				edges := g.Edges
				old := [2]*geo.Point{edges[0].Points[0], edges[1].Points[0]}
				guard, err := newRouteWorkGuard(t.Context(), "turns", maxRouteStageWorkUnits)
				if err != nil {
					t.Fatal(err)
				}
				switch test {
				case "fixed":
					edges[1].KeepExplicit = true
				case "label":
					edges[1].Label = &layoutgraph.Label{Text: "fixed", Width: 40, Height: 16}
					edges[1].Label.FixPosition()
				case "partial":
					edges = edges[:1]
				case "obstacle":
					if route == "diagonal" {
						cell(140, 140)
					} else {
						cell(120, 90)
					}
				case "budget":
					guard.limit = 64
				}
				if err := separateGridLinks(g, edges, guard); err != nil {
					t.Fatal(err)
				}
				for i, e := range g.Edges {
					if (e.Points[0] != old[i]) != (test == "clear") {
						t.Errorf("unexpected change to route %d: %v", i, e.Points)
					}
				}
			})
		}
	}
}
