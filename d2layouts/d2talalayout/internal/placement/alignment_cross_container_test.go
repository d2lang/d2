package placement

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

func TestAlignmentDeltasRespectsCrossContainerConnectedGap(t *testing.T) {
	g := layoutgraph.NewGraph()
	outer := layoutgraph.NewNode(1, 700, 1000)
	outer.TopLeft = geo.NewPoint(0, 0)
	cA := layoutgraph.NewNode(2, 252, 186)
	cA.TopLeft = geo.NewPoint(60, 60)
	cB := layoutgraph.NewNode(3, 259, 652)
	// Diagonally below-right of cA: horizontal gap is 27 (< ConnectedNodeGap=60),
	// vertical gap is 93 (>= ConnectedNodeGap=60).
	cB.TopLeft = geo.NewPoint(339, 339)

	leafA := layoutgraph.NewNode(4, 132, 66)
	leafA.TopLeft = geo.NewPoint(120, 120)
	leafB := layoutgraph.NewNode(5, 139, 532)
	leafB.TopLeft = geo.NewPoint(399, 399)

	g.AddNewNodeToContainer(nil, outer)
	g.AddNewNodeToContainer(outer, cA)
	g.AddNewNodeToContainer(outer, cB)
	g.AddNewNodeToContainer(cA, leafA)
	g.AddNewNodeToContainer(cB, leafB)
	e := g.Connect(leafA, leafB)

	xDiff, yDiff := alignmentDeltas(e, g)
	if yDiff != 0 {
		t.Fatalf("expected yDiff=0 when sibling containers are only 27px apart horizontally, got yDiff=%g (xDiff=%g)", yDiff, xDiff)
	}
	if xDiff == 0 {
		t.Fatalf("expected horizontal alignment xDiff != 0 when sibling containers have 93px vertical gap")
	}
}

func TestFenceRowSkipsAspectRatio1Container(t *testing.T) {
	g := layoutgraph.NewGraph()
	sq := layoutgraph.NewNode(1, 400, 400)
	sq.TopLeft = geo.NewPoint(0, 0)
	sq.SetShape(shape.REAL_SQUARE_TYPE)

	n1 := layoutgraph.NewNode(2, 80, 50)
	n1.TopLeft = geo.NewPoint(60, 60)
	n1.HerdAssignment = &layoutgraph.HerdAssignment{Orientation: geo.Top, Val: 60}

	n2 := layoutgraph.NewNode(3, 80, 50)
	n2.TopLeft = geo.NewPoint(60, 200) // staggered behind fence
	n2.HerdAssignment = &layoutgraph.HerdAssignment{Orientation: geo.Top, Val: 60}

	g.AddNewNodeToContainer(nil, sq)
	g.AddNewNodeToContainer(sq, n1)
	g.AddNewNodeToContainer(sq, n2)
	e := g.Connect(n1, n2)
	_ = e

	optim := &sizedOptimizer{g: g, cellSize: 20}
	row, err := optim.fenceRowOf(n2, nil)
	if err != nil {
		t.Fatalf("fenceRowOf error: %v", err)
	}
	if row.cells() != 0 {
		t.Fatalf("expected fenceRowOf to skip AspectRatio1 square container, got %d cells", row.cells())
	}
}
