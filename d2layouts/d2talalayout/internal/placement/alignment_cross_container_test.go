package placement

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/grouping"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

func TestAlignmentDeltasRespectsCrossContainerConnectedGap(t *testing.T) {
	t.Run("direct_sibling_containers", func(t *testing.T) {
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
	})

	t.Run("container_inside_active_cluster_vessel", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		outer := layoutgraph.NewNode(1, 700, 1000)
		outer.TopLeft = geo.NewPoint(0, 0)
		outer.SetContainer(true)
		cA := layoutgraph.NewNode(2, 252, 186)
		cA.TopLeft = geo.NewPoint(60, 60)
		cA.SetContainer(true)
		cASib := layoutgraph.NewNode(6, 40, 40)
		cASib.TopLeft = geo.NewPoint(60, 10)
		cB := layoutgraph.NewNode(3, 259, 652)
		cB.TopLeft = geo.NewPoint(339, 339)
		cB.SetContainer(true)

		leafA := layoutgraph.NewNode(4, 132, 66)
		leafA.TopLeft = geo.NewPoint(120, 120)
		leafB := layoutgraph.NewNode(5, 139, 532)
		leafB.TopLeft = geo.NewPoint(399, 399)

		g.AddNewNodeToContainer(nil, outer)
		g.AddNewNodeToContainer(outer, cA)
		g.AddNewNodeToContainer(outer, cASib)
		g.AddNewNodeToContainer(outer, cB)
		g.AddNewNodeToContainer(cA, leafA)
		g.AddNewNodeToContainer(cB, leafB)
		e := g.Connect(leafA, leafB)

		cluster := &layoutgraph.Cluster{
			Nodes:              []*layoutgraph.Node{cA, cASib},
			Graph:              g,
			Container:          outer,
			Arrangement:        layoutgraph.Column,
			DesiredArrangement: layoutgraph.Column,
		}
		cluster.Vessel = grouping.CreateVessel(cluster, 7)
		cluster.Vessel.TopLeft = geo.NewPoint(60, 10)
		grouping.AddCluster(g, cluster)

		fromAnc, toAnc := siblingAncestors(leafA, leafB)
		if fromAnc != cA || toAnc != cB {
			t.Fatalf("expected siblingAncestors=(cA, cB) across active cluster vessel, got (%v, %v)", fromAnc, toAnc)
		}
		xDiff, yDiff := alignmentDeltas(e, g)
		if yDiff != 0 {
			t.Fatalf("expected yDiff=0 with cluster-wrapped cA 27px horizontally from cB, got yDiff=%g", yDiff)
		}
		if xDiff == 0 {
			t.Fatalf("expected xDiff != 0 when cluster-wrapped cA has 93px vertical gap to cB")
		}
	})
}

func TestFenceRowSkipsAspectRatio1Container(t *testing.T) {
	t.Run("direct_square_container", func(t *testing.T) {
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
		g.Connect(n1, n2)

		optim := &sizedOptimizer{g: g, cellSize: 20}
		row, err := optim.fenceRowOf(n2, nil)
		if err != nil {
			t.Fatalf("fenceRowOf error: %v", err)
		}
		if row.cells() != 0 {
			t.Fatalf("expected fenceRowOf to skip AspectRatio1 square container, got %d cells", row.cells())
		}
	})

	t.Run("nested_rect_inside_circle_ancestor", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		outer := layoutgraph.NewNode(1, 600, 600)
		outer.TopLeft = geo.NewPoint(0, 0)
		outer.SetShape(shape.CIRCLE_TYPE)

		inner := layoutgraph.NewNode(2, 300, 300)
		inner.TopLeft = geo.NewPoint(150, 150)

		n1 := layoutgraph.NewNode(3, 80, 50)
		n1.TopLeft = geo.NewPoint(180, 180)
		n1.HerdAssignment = &layoutgraph.HerdAssignment{Orientation: geo.Top, Val: 180}

		n2 := layoutgraph.NewNode(4, 80, 50)
		n2.TopLeft = geo.NewPoint(180, 320)
		n2.HerdAssignment = &layoutgraph.HerdAssignment{Orientation: geo.Top, Val: 180}

		g.AddNewNodeToContainer(nil, outer)
		g.AddNewNodeToContainer(outer, inner)
		g.AddNewNodeToContainer(inner, n1)
		g.AddNewNodeToContainer(inner, n2)
		g.Connect(n1, n2)

		optim := &sizedOptimizer{g: g, cellSize: 20}
		row, err := optim.fenceRowOf(n2, nil)
		if err != nil {
			t.Fatalf("fenceRowOf error: %v", err)
		}
		if row.cells() != 0 {
			t.Fatalf("expected fenceRowOf to skip herd nested inside AspectRatio1 circle ancestor, got %d cells", row.cells())
		}
	})
}
