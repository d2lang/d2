package d2talalayout

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

func TestStraightCaptionClearsSpareFramePadding(t *testing.T) {
	for _, name := range []string{"right", "left", "package", "reversed", "fixed", "crowded", "attached", "bend", "other caption", "already clear", "round"} {
		t.Run(name, func(t *testing.T) {
			g := layoutgraph.NewGraph()
			add := func(parent *layoutgraph.Node, x, y, w, h float64) *layoutgraph.Node {
				n := layoutgraph.NewNode(layoutgraph.EntityID(len(g.Nodes)+1), w, h)
				n.SetShape(shape.SQUARE_TYPE)
				n.TopLeft = geo.NewPoint(x, y)
				g.AddNewNodeToContainer(parent, n)
				return n
			}
			f := add(nil, 0, 0, 200, 200)
			a := add(f, 80, 90, 60, 40)
			b := add(nil, 300, 90, 60, 40)
			if name == "left" {
				f.TopLeft.X = 160
				a.TopLeft.X = 220
				b.TopLeft.X = 0
			}
			x1, x2 := 140., 300.
			if name == "left" {
				x1, x2 = 220, 60
			}
			if name == "reversed" {
				a, b = b, a
				x1, x2 = x2, x1
			}
			e := g.Connect(a, b)
			e.Points = geo.Route{geo.NewPoint(x1, 110), geo.NewPoint(x2, 110)}
			e.Label = &layoutgraph.Label{Text: "crossing", Width: 60, Height: 16, Position: label.OutsideTopCenter}
			switch name {
			case "package":
				f.SetShape(shape.PACKAGE_TYPE)
			case "fixed":
				f.DesiredWidth = new(200.)
			case "crowded":
				add(f, 132, 32, 50, 30)
			case "attached":
				port := g.Connect(f, b)
				port.ID = 102
				port.Points = geo.Route{geo.NewPoint(200, 130), geo.NewPoint(300, 130)}
			case "bend":
				other := g.Connect(a, b)
				other.ID = 103
				other.Points = geo.Route{geo.NewPoint(140, 125), geo.NewPoint(185, 125), geo.NewPoint(185, 128), geo.NewPoint(300, 128)}
			case "other caption":
				other := g.Connect(a, b)
				other.ID = 104
				other.Points = geo.Route{geo.NewPoint(140, 125), geo.NewPoint(300, 125)}
				other.Label = &layoutgraph.Label{Text: "other", Width: 90, Height: 16, Position: label.OutsideBottomCenter}
			case "already clear":
				e.Label.Width = 20
			case "round":
				f.SetShape(shape.CIRCLE_TYPE)
			}
			result, err := containFrameConnections(t.Context(), seedInput{graph: g}, seedResult{graph: g})
			if err != nil {
				t.Fatal(err)
			}
			changed := name == "right" || name == "left" || name == "package" || name == "reversed"
			if f.Width != 200 || (result.graph != g) != changed {
				t.Fatalf("original width %v, resized %t", f.Width, result.graph != g)
			}
			if changed {
				moved := result.graph.Nodes[0]
				if moved.Width != 170 {
					t.Fatalf("unexpected width: %v", moved.Width)
				}
				for j, p := range e.Points {
					if !p.Equals(result.graph.Edges[0].Points[j]) {
						t.Fatal("moved endpoint")
					}
				}
			}
		})
	}
}
