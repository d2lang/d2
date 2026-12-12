package placement

import (
	"context"
	"math/rand"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestSizedOptimizerAbductedLongDistanceRequirements(t *testing.T) {
	ctx := context.Background()

	t.Run("resolves three abducted edges to same inner child", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		g.CellSize = 40

		src := layoutgraph.NewNode(1, 80, 60)
		src.TopLeft = geo.NewPoint(0, 0)
		g.AddNewNodeToContainer(nil, src)

		container := layoutgraph.NewNode(2, 240, 200)
		container.TopLeft = geo.NewPoint(200, 0)
		g.AddNewNodeToContainer(nil, container)

		child := layoutgraph.NewNode(3, 80, 60)
		child.TopLeft = geo.NewPoint(240, 40)
		g.AddNewNodeToContainer(container, child)

		var abductions []*layoutgraph.EdgeAbduction
		for i := 0; i < 3; i++ {
			e := g.Connect(src, container)
			e.ID = layoutgraph.EntityID(10 + i)
			e.MinWidth = 200
			e.MinHeight = 30
			abductions = append(abductions, &layoutgraph.EdgeAbduction{
				Edge:         e,
				CurrentFrom:  src,
				CurrentTo:    container,
				OriginallyTo: child,
			})
		}

		_, err := newSizedOptimizer(ctx, g, nil, abductions, rand.New(rand.NewSource(1)), nil)
		if err != nil {
			t.Fatal(err)
		}

		req, ok := src.LongDistanceNeighborRequirements[child]
		if !ok {
			t.Fatalf("expected src.LongDistanceNeighborRequirements to target original child, got %v", src.LongDistanceNeighborRequirements)
		}
		if req.EdgeCount != 3 || req.MaxWidth != 200 {
			t.Fatalf("unexpected requirements: %+v", req)
		}
		if container.LongDistanceNeighborRequirements != nil {
			t.Fatalf("container should skip its own abducted edges, got %v", container.LongDistanceNeighborRequirements)
		}
	})

	t.Run("does not merge abducted edges targeting distinct children of same container", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		g.CellSize = 40

		src := layoutgraph.NewNode(1, 80, 60)
		src.TopLeft = geo.NewPoint(0, 0)
		g.AddNewNodeToContainer(nil, src)

		container := layoutgraph.NewNode(2, 240, 260)
		container.TopLeft = geo.NewPoint(200, 0)
		g.AddNewNodeToContainer(nil, container)

		childA := layoutgraph.NewNode(3, 80, 60)
		childA.TopLeft = geo.NewPoint(240, 40)
		g.AddNewNodeToContainer(container, childA)

		childB := layoutgraph.NewNode(4, 80, 60)
		childB.TopLeft = geo.NewPoint(240, 140)
		g.AddNewNodeToContainer(container, childB)

		var abductions []*layoutgraph.EdgeAbduction
		for i, target := range []*layoutgraph.Node{childA, childB, childB} {
			e := g.Connect(src, container)
			e.ID = layoutgraph.EntityID(20 + i)
			e.MinWidth = 200
			e.MinHeight = 30
			abductions = append(abductions, &layoutgraph.EdgeAbduction{
				Edge:         e,
				CurrentFrom:  src,
				CurrentTo:    container,
				OriginallyTo: target,
			})
		}

		_, err := newSizedOptimizer(ctx, g, nil, abductions, rand.New(rand.NewSource(1)), nil)
		if err != nil {
			t.Fatal(err)
		}

		if src.LongDistanceNeighborRequirements != nil {
			t.Fatalf("expected no long-distance requirement when no single child has >=3 edges, got %v", src.LongDistanceNeighborRequirements)
		}
	})
}

func TestTransposeTwoEdgeContainerUsesMatchedSharedAncestor(t *testing.T) {
	ctx := context.Background()

	runCase := func(t *testing.T, edgeOrderReversed bool) {
		t.Helper()
		g := layoutgraph.NewGraph()
		g.CellSize = 40
		g.Directions[nil] = geo.Right

		// Long horizontal chain ending at anchor: x1 -> x2 -> anchor
		x1 := layoutgraph.NewNode(1, 60, 60)
		x1.TopLeft = geo.NewPoint(0, 0)
		x2 := layoutgraph.NewNode(2, 60, 60)
		x2.TopLeft = geo.NewPoint(120, 0)
		anchor := layoutgraph.NewNode(3, 60, 60)
		anchor.TopLeft = geo.NewPoint(240, 0)
		g.AddNewNodeToContainer(nil, x1)
		g.AddNewNodeToContainer(nil, x2)
		g.AddNewNodeToContainer(nil, anchor)

		e1 := g.Connect(x1, x2)
		e1.TargetArrowhead = layoutgraph.TriangleArrowhead
		e2 := g.Connect(x2, anchor)
		e2.TargetArrowhead = layoutgraph.TriangleArrowhead

		// Container below anchor holding node -> leaf, so transposing the container
		// to the right of anchor aligns with direction:right and improves cost.
		container := layoutgraph.NewNode(4, 220, 140)
		container.TopLeft = geo.NewPoint(160, 160)
		g.AddNewNodeToContainer(nil, container)

		mid := layoutgraph.NewNode(5, 60, 60)
		mid.TopLeft = geo.NewPoint(200, 200)
		leaf := layoutgraph.NewNode(6, 60, 60)
		leaf.TopLeft = geo.NewPoint(300, 200)
		g.AddNewNodeToContainer(container, mid)
		g.AddNewNodeToContainer(container, leaf)

		if edgeOrderReversed {
			// nodeA = leaf (len 1), nodeB = anchor (len 3) -> enters the `else` branch.
			eLeaf := g.Connect(mid, leaf)
			eLeaf.TargetArrowhead = layoutgraph.TriangleArrowhead
			eAnchor := g.Connect(anchor, mid)
			eAnchor.TargetArrowhead = layoutgraph.TriangleArrowhead
		} else {
			// nodeA = anchor (len 3), nodeB = leaf (len 1) -> enters the `if` branch.
			eAnchor := g.Connect(anchor, mid)
			eAnchor.TargetArrowhead = layoutgraph.TriangleArrowhead
			eLeaf := g.Connect(mid, leaf)
			eLeaf.TargetArrowhead = layoutgraph.TriangleArrowhead
		}

		origContainerTL := *container.TopLeft
		transposed, err := transpose(ctx, g, mid, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !transposed {
			t.Fatalf("expected 2-edge transpose to rotate container around anchor")
		}
		if *container.TopLeft == origContainerTL {
			t.Fatalf("expected container to move with its children, stayed at %v while mid moved to %v", *container.TopLeft, *mid.TopLeft)
		}
		if mid.TopLeft.X < container.TopLeft.X || mid.TopLeft.Y < container.TopLeft.Y ||
			mid.TopLeft.X+mid.Width > container.TopLeft.X+container.Width ||
			mid.TopLeft.Y+mid.Height > container.TopLeft.Y+container.Height {
			t.Fatalf("mid (%v) detached from container (%v, %.0fx%.0f)", *mid.TopLeft, *container.TopLeft, container.Width, container.Height)
		}
		if leaf.TopLeft.X < container.TopLeft.X || leaf.TopLeft.Y < container.TopLeft.Y ||
			leaf.TopLeft.X+leaf.Width > container.TopLeft.X+container.Width ||
			leaf.TopLeft.Y+leaf.Height > container.TopLeft.Y+container.Height {
			t.Fatalf("leaf (%v) detached from container (%v, %.0fx%.0f)", *leaf.TopLeft, *container.TopLeft, container.Width, container.Height)
		}
	}

	t.Run("centerNode is nodeA", func(t *testing.T) {
		runCase(t, false)
	})
	t.Run("centerNode is nodeB", func(t *testing.T) {
		runCase(t, true)
	})
}
