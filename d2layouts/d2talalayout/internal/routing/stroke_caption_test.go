package routing

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestRouteEdgesProtectsWideStrokeCaption(t *testing.T) {
	g := layoutgraph.NewGraph()
	add := func(id int64, x, y float64) *layoutgraph.Node {
		n := g.AddNode(layoutgraph.NewNode(id, 60, 40))
		n.TopLeft = geo.NewPoint(x, y)
		return n
	}
	existing := g.Connect(add(1, 0, 160), add(2, 540, 160))
	existing.Points = geo.Route{{X: 60, Y: 180}, {X: 540, Y: 180}}
	existing.Style.StrokeWidth = &layoutgraph.StyleScalar{Value: "15"}
	existing.Label = &layoutgraph.Label{Text: "Receipt", Width: 120, Height: 24, Position: label.OutsideTopCenter}
	selected := g.Connect(add(3, 100, 139), add(4, 440, 139))
	if err := RouteEdges(t.Context(), g, []*layoutgraph.Edge{selected}); err != nil {
		t.Fatal(err)
	}
	tl, _ := label.OutsideTopCenter.GetPointOnRoute(existing.Points, 15, 0, 120, 24)
	box := geo.NewBox(tl, 120, 24)
	if len(selected.Points) < 2 {
		t.Fatal("missing route")
	}
	for i := 1; i < len(selected.Points); i++ {
		if segmentIntersectsBox(selected.Points[i-1], selected.Points[i], box) {
			t.Errorf("segment %v to %v slices through rendered caption at %v", selected.Points[i-1], selected.Points[i], tl)
		}
	}
}
