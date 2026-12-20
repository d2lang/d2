package placement

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
)

func TestCloseHerdRowHoleDoesNotDoubleTranslateNestedContainerChild(t *testing.T) {
	// Build nested containers outer -> inner -> leaf, where closeHerdRowHole
	// starts at inner (queueing leaf into movers), and an aligned edge from
	// leaf to a sibling inside outer pulls outer into queue (queueing inner
	// into movers). leaf must move once by -shift, not twice by -2*shift.
	g := layoutgraph.NewGraph()
	add := func(id layoutgraph.EntityID, parent *layoutgraph.Node, x, y, w, h float64) *layoutgraph.Node {
		n := layoutgraph.NewNode(id, w, h)
		n.TopLeft = geo.NewPoint(x, y)
		g.AddNewNodeToContainer(parent, n)
		return n
	}

	outer := add(1, nil, 0, 0, 500, 300)
	// Anchor left of hole [80, 180] in outer.
	_ = add(2, outer, 20, 20, 40, 40)
	// Sibling in outer past hole, lined up vertically with leaf inside inner.
	sib := add(3, outer, 220, 20, 60, 40)
	// Inner container past hole in outer, containing leaf past hole.
	inner := add(4, outer, 200, 120, 120, 100)
	leaf := add(5, inner, 220, 150, 60, 40)
	// Edge lined up vertically across a horizontal row (same center X=250).
	e := g.Connect(leaf, sib)
	e.ID = 10

	hole := rowHole{horizontal: true, low: 80, high: 180, shift: 100}
	txn, err := g.NewRequestTransaction(t.Context(), layoutgraph.TransactionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	guard, err := limits.NewOptimizationWorkGuard(t.Context(), "test-herd-hole", 100000)
	if err != nil {
		t.Fatal(err)
	}

	origInnerX := inner.TopLeft.X
	origLeafX := leaf.TopLeft.X
	origSibX := sib.TopLeft.X

	moved, err := closeHerdRowHole(t.Context(), g, txn, inner, hole, nil, guard)
	if err != nil {
		t.Fatal(err)
	}
	if !moved {
		t.Fatalf("expected closeHerdRowHole to close horizontal hole")
	}
	if inner.TopLeft.X != origInnerX-hole.shift {
		t.Fatalf("inner X=%v, want %v", inner.TopLeft.X, origInnerX-hole.shift)
	}
	if sib.TopLeft.X != origSibX-hole.shift {
		t.Fatalf("sib X=%v, want %v", sib.TopLeft.X, origSibX-hole.shift)
	}
	if leaf.TopLeft.X != origLeafX-hole.shift {
		t.Fatalf("nested leaf double-translated: got X=%v, want %v (orig %v - shift %v)",
			leaf.TopLeft.X, origLeafX-hole.shift, origLeafX, hole.shift)
	}
}

func TestIsRotatablePeerFlowRejectsClusterVessel(t *testing.T) {
	master := layoutgraph.NewGraph()
	sg := layoutgraph.NewGraph()

	vessel := layoutgraph.NewNode(1, 100, 60)
	vessel.TopLeft = geo.NewPoint(0, 0)
	member := layoutgraph.NewNode(2, 40, 40)
	member.TopLeft = geo.NewPoint(10, 10)
	peer := layoutgraph.NewNode(3, 60, 60)
	peer.TopLeft = geo.NewPoint(200, 0)

	cluster := &layoutgraph.Cluster{
		Vessel: vessel,
		Nodes:  []*layoutgraph.Node{member},
	}
	member.Cluster = cluster
	master.Clusters[vessel] = cluster
	master.AddNewNodeToContainer(nil, vessel)
	master.AddNewNodeToContainer(nil, peer)
	sg.AddNewNodeToContainer(nil, vessel)
	sg.AddNewNodeToContainer(nil, peer)
	sg.Connect(vessel, peer)

	if isRotatablePeerFlow(master, sg) {
		t.Fatalf("isRotatablePeerFlow accepted subgraph containing a cluster vessel")
	}
}
