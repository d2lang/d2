package routing

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// Two routes that turn away from each other at a shared corner touch there
// without crossing. Exchanging their ports would straighten both through that
// corner and make them cross.
func TestSwapEdgePortsLeavesTouchingCornersAlone(t *testing.T) {
	// . ┌──────┐
	// . │ top  ├────┐
	// . └──────┘    │
	// . ┌──────┐    └──────────┐      The route from top turns right at the
	// . │ low  ├────┐          │      corner where the route from low turns
	// . └──────┘    │       ┌──▼──┐   down.
	// .             └──────►│  n  │
	// .                     └─────┘
	g := layoutgraph.NewGraph()
	top := g.AddNode(layoutgraph.NewNode(1, 145, 66))
	top.TopLeft = geo.NewPoint(120, 120)
	low := g.AddNode(layoutgraph.NewNode(2, 145, 66))
	low.TopLeft = geo.NewPoint(120, 206)
	n := g.AddNode(layoutgraph.NewNode(3, 141, 66))
	n.TopLeft = geo.NewPoint(495, 297)
	for _, node := range []*layoutgraph.Node{top, low, n} {
		g.AddNodeToContainer(nil, node)
	}

	fromTop := g.Connect(top, n)
	fromTop.TargetArrowhead = layoutgraph.TriangleArrowhead
	fromTop.Points = []*geo.Point{
		geo.NewPoint(265, 153),
		geo.NewPoint(380, 153),
		geo.NewPoint(380, 239),
		geo.NewPoint(530, 239),
		geo.NewPoint(530, 297),
	}
	fromLow := g.Connect(low, n)
	fromLow.TargetArrowhead = layoutgraph.TriangleArrowhead
	fromLow.Points = []*geo.Point{
		geo.NewPoint(265, 239),
		geo.NewPoint(380, 239),
		geo.NewPoint(380, 330),
		geo.NewPoint(495, 330),
	}
	want := map[*layoutgraph.Edge][]geo.Point{}
	for _, edge := range []*layoutgraph.Edge{fromTop, fromLow} {
		for _, point := range edge.Points {
			want[edge] = append(want[edge], *point)
		}
	}

	if _, err := swapEdgePorts(context.Background(), n); err != nil {
		t.Fatal(err)
	}

	for edge, points := range want {
		if len(edge.Points) != len(points) {
			t.Fatalf("a touching route went from %d points to %d", len(points), len(edge.Points))
		}
		for i, point := range points {
			if !point.Equals(edge.Points[i]) {
				t.Fatalf("a touching route moved from %+v to %+v at point %d", point, *edge.Points[i], i)
			}
		}
	}
}
