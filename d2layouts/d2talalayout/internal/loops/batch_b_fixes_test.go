package loops

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestRouteSelectedReservesFrozenCornerArrowhead(t *testing.T) {
	// Node with a frozen directed loop (a -> a) already routed on Corner 0 (Left-Top).
	// Routing a newly selected undirected loop (a -- a) via RouteSelected must
	// respect Corner 0's arrowhead occupancy and place the undirected loop on
	// an open corner rather than stacking it on Corner 0.
	g := layoutgraph.NewGraph()
	n := layoutgraph.NewNode(1, 100, 60)
	n.TopLeft = geo.NewPoint(100, 100)
	g.AddNewNodeToContainer(nil, n)

	frozen := g.Connect(n, n)
	frozen.ID = 1
	frozen.TargetArrowhead = layoutgraph.TriangleArrowhead
	// Route frozen onto Corner 0 (Left-Top).
	Route(n)

	added := g.Connect(n, n)
	added.ID = 2
	// Undirected loop (no arrowheads): different arrowhead category from frozen.

	RouteSelected(n, map[*layoutgraph.Edge]struct{}{added: {}})

	if len(added.Points) < 2 {
		t.Fatalf("RouteSelected produced empty route for added loop")
	}
	if added.Points[0].Equals(frozen.Points[0]) && added.Points[len(added.Points)-1].Equals(frozen.Points[len(frozen.Points)-1]) {
		t.Fatalf("RouteSelected stacked undirected loop onto Corner 0 already occupied by directed frozen loop: frozen=%v added=%v",
			frozen.Points, added.Points)
	}
}
