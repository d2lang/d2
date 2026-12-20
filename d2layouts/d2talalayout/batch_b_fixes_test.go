package d2talalayout

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

func TestFinishSpacingShortensThreePointLRoutesWithoutInteriorRuns(t *testing.T) {
	// Graph with ONLY 3-point L-routes (no edge with >= 4 points, so hasInteriorRun
	// is false). Edge a -> b takes a long 3-point L detour far beyond the direct
	// horizontal gap between a and b. finishSpacing must still run paint.shortenRoutes
	// and replace the 3-point detour with a shorter direct route.
	g := layoutgraph.NewGraph()
	a := layoutgraph.NewNode(1, 100, 80)
	a.SetShape(shape.SQUARE_TYPE)
	a.TopLeft = geo.NewPoint(0, 0) // center Y = 40
	b := layoutgraph.NewNode(2, 100, 120)
	b.SetShape(shape.SQUARE_TYPE)
	b.TopLeft = geo.NewPoint(160, -20) // center Y = 40, left face spans [-20..100]
	g.AddNewNodeToContainer(nil, a)
	g.AddNewNodeToContainer(nil, b)

	e := g.Connect(a, b)
	e.ID = 10
	e.TargetArrowhead = layoutgraph.TriangleArrowhead
	// 3-point L-route exiting a's bottom (50,80) -> (50,95) -> b's left (160,95):
	// length = 125 vs direct center-to-center route (100,40) -> (160,40) of length 60.
	e.Points = []*geo.Point{
		geo.NewPoint(50, 80),
		geo.NewPoint(50, 95),
		geo.NewPoint(160, 95),
	}

	input := seedInput{graph: g}
	base, err := evaluateSeedResult(t.Context(), input, g)
	if err != nil {
		t.Fatal(err)
	}
	beforeLen := totalVisibleRouteLength(base.graph)

	got, err := finishSpacing(t.Context(), input, base, nil)
	if err != nil {
		t.Fatal(err)
	}
	afterLen := totalVisibleRouteLength(got.graph)
	if afterLen >= beforeLen-10 {
		t.Fatalf("finishSpacing did not shorten 3-point L-route when hasInteriorRun=false: before=%v after=%v points=%v",
			beforeLen, afterLen, got.graph.Edges[0].Points)
	}
}
