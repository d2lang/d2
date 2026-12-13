package quality

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestInspectDoesNotFlagContainerToDescendantMultiSegmentRoute(t *testing.T) {
	ctx := context.Background()

	g := layoutgraph.NewGraph()
	g.CellSize = 40

	container := layoutgraph.NewNode(1, 300, 240)
	container.TopLeft = geo.NewPoint(0, 0)
	g.AddNewNodeToContainer(nil, container)

	child := layoutgraph.NewNode(2, 80, 60)
	child.TopLeft = geo.NewPoint(160, 140)
	g.AddNewNodeToContainer(container, child)

	// Container -> descendant 3-segment route travelling inside container.
	eOut := g.Connect(container, child)
	eOut.ID = 10
	eOut.Points = []*geo.Point{
		geo.NewPoint(100, 0),
		geo.NewPoint(100, 80),
		geo.NewPoint(200, 80),
		geo.NewPoint(200, 140),
	}

	// Descendant -> container 3-segment route travelling inside container.
	eIn := g.Connect(child, container)
	eIn.ID = 11
	eIn.Points = []*geo.Point{
		geo.NewPoint(160, 170),
		geo.NewPoint(60, 170),
		geo.NewPoint(60, 220),
		geo.NewPoint(60, 240),
	}

	metrics, err := Inspect(ctx, g)
	if err != nil {
		t.Fatal(err)
	}
	if metrics.RouteObstructions != 0 {
		t.Fatalf("expected 0 RouteObstructions for container-to-descendant routes, got %d", metrics.RouteObstructions)
	}
}
