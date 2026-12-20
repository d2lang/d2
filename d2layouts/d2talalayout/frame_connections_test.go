package d2talalayout

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
	"github.com/d2lang/d2/lib/shape"
)

// A route detours beyond both nested frames. Even though the route is
// unchanged, expanding either frame must be safe for its surroundings.
func TestFitNestedConnectionBounds(t *testing.T) {
	for _, name := range []string{"room", "sibling", "near sibling", "title", "attached", "fixed width", "round", "square", "already contained"} {
		t.Run(name, func(t *testing.T) {
			g := layoutgraph.NewGraph()
			add := func(parent *layoutgraph.Node, x, y, w, h float64) *layoutgraph.Node {
				n := layoutgraph.NewNode(layoutgraph.EntityID(len(g.Nodes)+1), w, h)
				n.SetShape(shape.SQUARE_TYPE)
				n.TopLeft = geo.NewPoint(x, y)
				g.AddNewNodeToContainer(parent, n)
				return n
			}
			outer := add(nil, 0, 0, 260, 260)
			frame := add(outer, 30, 30, 200, 200)
			a, b := add(frame, 90, 75, 20, 30), add(frame, 90, 155, 20, 30)
			e := g.Connect(a, b)
			e.Points = geo.Route{geo.NewPoint(110, 90), geo.NewPoint(300, 90), geo.NewPoint(300, 170), geo.NewPoint(110, 170)}
			switch name {
			case "sibling":
				add(nil, 275, 110, 20, 20)
			case "near sibling":
				add(nil, 350, 110, 20, 20)
			case "title":
				frame.Label = &layoutgraph.Label{Text: "frame", Width: 40, Height: 20, Position: label.InsideTopCenter}
				add(frame, 165, 40, 20, 10)
			case "attached":
				next := add(nil, 400, 180, 40, 40)
				link := g.Connect(frame, next)
				link.ID = 100
				link.Points = geo.Route{geo.NewPoint(230, 200), geo.NewPoint(400, 200)}
			case "fixed width":
				frame.DesiredWidth = new(200.0)
			case "square":
				frame.SetShape(shape.REAL_SQUARE_TYPE)
			case "round":
				frame.SetShape(shape.CIRCLE_TYPE)
			case "already contained":
				e.Points[1].X, e.Points[2].X = 200, 200
			}
			result, err := containFrameConnections(t.Context(), seedInput{graph: g}, seedResult{graph: g})
			if err != nil {
				t.Fatal(err)
			}
			if outer.Width != 260 || frame.Width != 200 {
				t.Fatal("trial changed the original layout")
			}
			if name != "room" {
				if result.graph != g {
					t.Fatal("expected the original layout")
				}
				return
			}
			outer, frame = result.graph.Nodes[0], result.graph.Nodes[1]
			if frame.TopLeft.X+frame.Width <= 300 || outer.Width <= frame.TopLeft.X+frame.Width {
				t.Fatal("inner and outer frames must both enclose the detour")
			}
			for i, p := range result.graph.Edges[0].Points {
				if !p.Equals(e.Points[i]) {
					t.Fatal("fitting the frame moved a route point")
				}
			}
		})
	}
}

func TestFrameConnectionBoundsUseRenderedCaption(t *testing.T) {
	e := &layoutgraph.Edge{
		Points: geo.Route{geo.NewPoint(0, 0), geo.NewPoint(120.25, 0)},
		Label:  &layoutgraph.Label{Text: "send", Width: 40, Height: 20, Position: label.OutsideTopCenter},
	}
	e.Style.StrokeWidth = &layoutgraph.StyleScalar{Value: "12"}
	ink := frameConnectionBounds(e)
	if ink[1] != e.RenderedLabelTopLeft().Y || ink[2] != 120.25 {
		t.Fatalf("bounds %v must cover the offset caption and the entire shaft", ink)
	}
}
