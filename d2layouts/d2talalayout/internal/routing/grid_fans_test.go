package routing

import (
	"slices"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestGridFanClearance(t *testing.T) {
	for _, tc := range []string{"clear", "rotated", "obstacle", "wire", "caption", "explicit", "unselected", "different rows"} {
		t.Run(tc, func(t *testing.T) {
			g := layoutgraph.NewGraph()
			add := func(parent *layoutgraph.Node, x, y, w, h float64) *layoutgraph.Node {
				n := layoutgraph.NewNode(int64(len(g.Nodes)+1), w, h)
				n.TopLeft = geo.NewPoint(x, y)
				g.AddNewNodeToContainer(parent, n)
				return n
			}
			hub := add(nil, 0, 0, 300, 40)
			frame := add(nil, 0, 100, 300, 180)
			hub.GridCell, frame.GridCell = true, true
			for _, x := range []float64{80, 220} {
				e := g.Connect(hub, add(frame, x-20, 180, 40, 40))
				e.TargetArrowhead = layoutgraph.TriangleArrowhead
				e.Points = shortcutTestPoints(x-20, 40, x-20, 120, x, 120, x, 180)
			}
			selected := g.Edges
			want := geo.Point{X: 150, Y: 40}
			switch tc {
			case "rotated":
				for _, n := range g.Nodes {
					n.TopLeft.X, n.TopLeft.Y = n.TopLeft.Y, n.TopLeft.X
					n.Width, n.Height = n.Height, n.Width
				}
				for _, e := range g.Edges {
					for _, p := range e.Points {
						p.X, p.Y = p.Y, p.X
					}
				}
				want.X, want.Y = want.Y, want.X
			case "obstacle":
				// Only the second proposed arm hits this shape.
				add(frame, 170, 130, 20, 20)
			case "wire":
				e := g.Connect(add(nil, 90, 60, 20, 20), add(nil, 190, 60, 20, 20))
				e.Points = shortcutTestPoints(110, 70, 190, 70)
			case "caption":
				g.Edges[1].Label = &layoutgraph.Label{Text: "link", Width: 20, Height: 14, Position: label.InsideMiddleCenter}
			case "explicit":
				g.Edges[1].KeepExplicit = true
			case "unselected":
				selected = selected[:1]
			case "different rows":
				g.Edges[1].To.TopLeft.Y += 40
				g.Edges[1].Points[3].Y += 40
			}
			var saved [][]*geo.Point
			for _, e := range g.Edges {
				saved = append(saved, slices.Clone(e.Points))
			}
			if err := RefineOrdinaryFanLanes(t.Context(), g, selected); err != nil {
				t.Fatal(err)
			}
			for i, e := range g.Edges {
				if tc == "clear" || tc == "rotated" {
					if *e.Points[0] != want || *e.Points[1] != *g.Edges[0].Points[1] {
						t.Errorf("missing shared stem on edge %d", i)
					}
				} else if !slices.Equal(e.Points, saved[i]) {
					t.Errorf("replaced edge %d of an ineligible group", i)
				}
			}
		})
	}
}
