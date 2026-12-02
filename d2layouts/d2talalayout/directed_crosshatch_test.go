package d2talalayout

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestCountRouteDiagonalsSkipsForwardCrosshatchedClusterEdges(t *testing.T) {
	g := layoutgraph.NewGraph()
	g.Directions[nil] = geo.Bottom
	a := layoutgraph.NewNode(1, 50, 50)
	a.TopLeft = geo.NewPoint(0, 0)
	b := layoutgraph.NewNode(2, 50, 50)
	b.TopLeft = geo.NewPoint(80, 0)
	c := layoutgraph.NewNode(3, 50, 50)
	c.TopLeft = geo.NewPoint(40, 150)
	d := layoutgraph.NewNode(4, 50, 50)
	d.TopLeft = geo.NewPoint(140, 300)
	eNode := layoutgraph.NewNode(6, 50, 50)
	eNode.TopLeft = geo.NewPoint(160, 0)
	vessel := layoutgraph.NewNode(5, 130, 50)
	for _, n := range []*layoutgraph.Node{a, b, c, d, eNode} {
		g.AddNewNodeToContainer(nil, n)
	}

	// Forward downward 2-point cluster crosshatch -> skipped.
	forwardClusterEdge := g.Connect(a, c)
	forwardClusterEdge.TargetArrowhead = layoutgraph.TriangleArrowhead
	forwardClusterEdge.Points = []*geo.Point{geo.NewPoint(25, 50), geo.NewPoint(65, 150)}

	// Sideways 2-point cluster crosshatch violating direction: down -> counted (+1).
	sidewaysClusterEdge := g.Connect(b, eNode)
	sidewaysClusterEdge.TargetArrowhead = layoutgraph.TriangleArrowhead
	sidewaysClusterEdge.Points = []*geo.Point{geo.NewPoint(130, 20), geo.NewPoint(160, 40)}

	// Non-cluster 2-point diagonal fallback -> counted (+1).
	fallbackEdge := g.Connect(c, d)
	fallbackEdge.TargetArrowhead = layoutgraph.TriangleArrowhead
	fallbackEdge.Points = []*geo.Point{geo.NewPoint(80, 200), geo.NewPoint(140, 300)}

	// Multi-segment diagonal on a cluster edge -> counted (+2).
	multiSegClusterEdge := g.Connect(b, c)
	multiSegClusterEdge.TargetArrowhead = layoutgraph.TriangleArrowhead
	multiSegClusterEdge.Points = []*geo.Point{
		geo.NewPoint(100, 50),
		geo.NewPoint(120, 100),
		geo.NewPoint(80, 150),
	}

	g.Clusters = map[*layoutgraph.Node]*layoutgraph.Cluster{
		vessel: {
			Vessel: vessel,
			Nodes:  []*layoutgraph.Node{a, b},
			EdgeAbductions: []*layoutgraph.EdgeAbduction{
				{Edge: forwardClusterEdge, OriginallyFrom: a, CurrentFrom: vessel, CurrentTo: c},
				{Edge: sidewaysClusterEdge, OriginallyFrom: b, CurrentFrom: vessel, CurrentTo: eNode},
				{Edge: multiSegClusterEdge, OriginallyFrom: b, CurrentFrom: vessel, CurrentTo: c},
			},
		},
	}

	if got := countRouteDiagonals(g); got != 4 {
		t.Fatalf("countRouteDiagonals = %d, want 4", got)
	}
}
