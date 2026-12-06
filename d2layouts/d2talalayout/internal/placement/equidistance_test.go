package placement

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placementcost"
	"github.com/d2lang/d2/lib/geo"
)

func runEquidistanceHorizontal(t *testing.T, g *layoutgraph.Graph, n *layoutgraph.Node) bool {
	t.Helper()
	ctx, _, err := layoutgraph.EnsureTransactionWorkGuard(t.Context(), "EquidistanceTest")
	if err != nil {
		t.Fatal(err)
	}
	guard, err := limits.NewWorkGuard(ctx, "EquidistanceReachability", limits.MaxEngineWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	scores := placementcost.NewEdgeLengthSession(g, placementcost.EdgeLengthOptions{
		IncludeNodeSizes:  true,
		EnforceMinimumGap: false,
		PenalizeDirection: true,
	})
	defer scores.Close()

	moved, err := equidistanceNodeGuarded(ctx, n, g, true, guard, scores)
	if err != nil {
		t.Fatal(err)
	}
	return moved
}

func TestEquidistanceDoesNotMoveAnchorsOrAncestors(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	g.CellSize = 20

	back := layoutgraph.NewNode(1, 60, 60)
	back.TopLeft = geo.NewPoint(0, 100)

	mid := layoutgraph.NewNode(2, 60, 60)
	mid.TopLeft = geo.NewPoint(80, 100)

	front := layoutgraph.NewNode(3, 160, 160)
	front.SetContainer(true)
	front.TopLeft = geo.NewPoint(280, 50)

	frontChild := layoutgraph.NewNode(4, 40, 40)
	frontChild.TopLeft = geo.NewPoint(340, 110)

	side := layoutgraph.NewNode(5, 60, 60)
	side.TopLeft = geo.NewPoint(80, 260)

	for _, n := range []*layoutgraph.Node{back, mid, front, frontChild, side} {
		g.AddNode(n)
	}
	g.AddNodeToContainer(nil, back)
	g.AddNodeToContainer(nil, mid)
	g.AddNodeToContainer(nil, front)
	g.AddNodeToContainer(nil, side)
	g.AddNodeToContainer(front, frontChild)

	g.Connect(back, mid)
	g.Connect(mid, front)
	g.Connect(mid, side)
	g.Connect(side, frontChild)

	origBackX, origFrontX, origFrontChildX := back.TopLeft.X, front.TopLeft.X, frontChild.TopLeft.X
	moved := runEquidistanceHorizontal(t, g, mid)
	if !moved {
		t.Fatal("expected mid to move to the midpoint between back and front")
	}
	if mid.TopLeft.X != 140 || side.TopLeft.X != 140 {
		t.Fatalf("got mid.X=%.1f side.X=%.1f, want both 140.0", mid.TopLeft.X, side.TopLeft.X)
	}
	if back.TopLeft.X != origBackX || front.TopLeft.X != origFrontX || frontChild.TopLeft.X != origFrontChildX {
		t.Fatalf("anchor moved: back=%.1f (want %.1f) front=%.1f (want %.1f) frontChild=%.1f (want %.1f)",
			back.TopLeft.X, origBackX, front.TopLeft.X, origFrontX, frontChild.TopLeft.X, origFrontChildX)
	}
}

func TestEquidistanceExcludesPromotedAnchorSiblings(t *testing.T) {
	t.Parallel()

	g := layoutgraph.NewGraph()
	g.CellSize = 20

	// backCont holds {backLeaf, backSibling}; frontCont holds {frontLeaf, frontSibling}.
	// mid connects horizontally to backLeaf and frontLeaf, and vertically to side;
	// side connects to backSibling and frontSibling. nearestBack promotes to backCont
	// and nearestFront promotes to frontCont, so neither sibling may be moved with mid/side.
	backCont := layoutgraph.NewNode(1, 160, 300)
	backCont.SetContainer(true)
	backCont.TopLeft = geo.NewPoint(0, 40)

	backLeaf := layoutgraph.NewNode(2, 40, 40)
	backLeaf.TopLeft = geo.NewPoint(60, 100)

	backSibling := layoutgraph.NewNode(3, 40, 40)
	backSibling.TopLeft = geo.NewPoint(60, 240)

	mid := layoutgraph.NewNode(4, 60, 60)
	mid.TopLeft = geo.NewPoint(200, 90)

	frontCont := layoutgraph.NewNode(5, 160, 300)
	frontCont.SetContainer(true)
	frontCont.TopLeft = geo.NewPoint(420, 40)

	frontLeaf := layoutgraph.NewNode(6, 40, 40)
	frontLeaf.TopLeft = geo.NewPoint(480, 100)

	frontSibling := layoutgraph.NewNode(7, 40, 40)
	frontSibling.TopLeft = geo.NewPoint(480, 240)

	side := layoutgraph.NewNode(8, 60, 60)
	side.TopLeft = geo.NewPoint(200, 230)

	for _, n := range []*layoutgraph.Node{backCont, backLeaf, backSibling, mid, frontCont, frontLeaf, frontSibling, side} {
		g.AddNode(n)
	}
	g.AddNodeToContainer(nil, backCont)
	g.AddNodeToContainer(backCont, backLeaf)
	g.AddNodeToContainer(backCont, backSibling)
	g.AddNodeToContainer(nil, mid)
	g.AddNodeToContainer(nil, frontCont)
	g.AddNodeToContainer(frontCont, frontLeaf)
	g.AddNodeToContainer(frontCont, frontSibling)
	g.AddNodeToContainer(nil, side)

	g.Connect(backLeaf, mid)
	g.Connect(mid, frontLeaf)
	g.Connect(mid, side)
	g.Connect(side, backSibling)
	g.Connect(side, frontSibling)

	origBackContX, origBackSiblingX := backCont.TopLeft.X, backSibling.TopLeft.X
	origFrontContX, origFrontSiblingX := frontCont.TopLeft.X, frontSibling.TopLeft.X
	moved := runEquidistanceHorizontal(t, g, mid)
	if !moved {
		t.Fatal("expected mid to center between backCont and frontCont")
	}
	if mid.TopLeft.X != 260 || side.TopLeft.X != 260 {
		t.Fatalf("got mid.X=%.1f side.X=%.1f, want both 260.0", mid.TopLeft.X, side.TopLeft.X)
	}
	if backCont.TopLeft.X != origBackContX || backSibling.TopLeft.X != origBackSiblingX ||
		frontCont.TopLeft.X != origFrontContX || frontSibling.TopLeft.X != origFrontSiblingX {
		t.Fatalf("promoted anchor moved: backCont=%.1f backSibling=%.1f frontCont=%.1f frontSibling=%.1f",
			backCont.TopLeft.X, backSibling.TopLeft.X, frontCont.TopLeft.X, frontSibling.TopLeft.X)
	}
}

func TestEquidistanceDedupsNestedConnectedAndRespectsFixedDescendants(t *testing.T) {
	t.Parallel()

	t.Run("nested connected container and child move once", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		g.CellSize = 20

		back := layoutgraph.NewNode(1, 60, 60)
		back.TopLeft = geo.NewPoint(0, 100)
		mid := layoutgraph.NewNode(2, 60, 60)
		mid.TopLeft = geo.NewPoint(80, 100)
		front := layoutgraph.NewNode(3, 60, 60)
		front.TopLeft = geo.NewPoint(280, 100)

		// Put two children inside sideCont and connect mid to BOTH sideCont and
		// sideChild so both enter otherConnected; without ancestor dedup, sideChild
		// would be translated twice (2*diff) relative to sidePeer.
		sideCont := layoutgraph.NewNode(4, 240, 160)
		sideCont.SetContainer(true)
		sideCont.TopLeft = geo.NewPoint(10, 220)
		sideChild := layoutgraph.NewNode(5, 40, 40)
		sideChild.TopLeft = geo.NewPoint(70, 280)
		sidePeer := layoutgraph.NewNode(6, 40, 40)
		sidePeer.TopLeft = geo.NewPoint(150, 280)

		for _, n := range []*layoutgraph.Node{back, mid, front, sideCont, sideChild, sidePeer} {
			g.AddNode(n)
		}
		g.AddNodeToContainer(nil, back)
		g.AddNodeToContainer(nil, mid)
		g.AddNodeToContainer(nil, front)
		g.AddNodeToContainer(nil, sideCont)
		g.AddNodeToContainer(sideCont, sideChild)
		g.AddNodeToContainer(sideCont, sidePeer)

		g.Connect(back, mid)
		g.Connect(mid, front)
		g.Connect(mid, sideCont)
		g.Connect(mid, sideChild)

		origContX, origChildX, origPeerX := sideCont.TopLeft.X, sideChild.TopLeft.X, sidePeer.TopLeft.X
		moved := runEquidistanceHorizontal(t, g, mid)
		if !moved {
			t.Fatal("expected mid to move")
		}
		diff := mid.TopLeft.X - 80
		if diff <= 0 {
			t.Fatalf("expected positive horizontal shift, got %.1f", diff)
		}
		if sideCont.TopLeft.X != origContX+diff || sideChild.TopLeft.X != origChildX+diff || sidePeer.TopLeft.X != origPeerX+diff {
			t.Fatalf("nested connected double-moved: cont=%.1f (want %.1f) child=%.1f (want %.1f) peer=%.1f (want %.1f)",
				sideCont.TopLeft.X, origContX+diff, sideChild.TopLeft.X, origChildX+diff, sidePeer.TopLeft.X, origPeerX+diff)
		}
	})

	t.Run("fixed descendant inside connected container prevents moving container", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		g.CellSize = 20

		back := layoutgraph.NewNode(1, 60, 60)
		back.TopLeft = geo.NewPoint(0, 100)
		mid := layoutgraph.NewNode(2, 60, 60)
		mid.TopLeft = geo.NewPoint(80, 100)
		front := layoutgraph.NewNode(3, 60, 60)
		front.TopLeft = geo.NewPoint(280, 100)

		// Connect mid only to sideCont (not directly to fixedChild) so the container
		// fixed-descendant BFS must catch fixedChild and reject moving sideCont.
		sideCont := layoutgraph.NewNode(4, 160, 160)
		sideCont.SetContainer(true)
		sideCont.TopLeft = geo.NewPoint(30, 220)
		fixedChild := layoutgraph.NewNode(5, 40, 40)
		fixedChild.TopLeft = geo.NewPoint(90, 280)
		fixedChild.FixedTopLeft = geo.NewPoint(90, 280)

		for _, n := range []*layoutgraph.Node{back, mid, front, sideCont, fixedChild} {
			g.AddNode(n)
		}
		g.AddNodeToContainer(nil, back)
		g.AddNodeToContainer(nil, mid)
		g.AddNodeToContainer(nil, front)
		g.AddNodeToContainer(nil, sideCont)
		g.AddNodeToContainer(sideCont, fixedChild)

		g.Connect(back, mid)
		g.Connect(mid, front)
		g.Connect(mid, sideCont)

		origContX, origFixedX := sideCont.TopLeft.X, fixedChild.TopLeft.X
		_ = runEquidistanceHorizontal(t, g, mid)
		if sideCont.TopLeft.X != origContX || fixedChild.TopLeft.X != origFixedX {
			t.Fatalf("fixed descendant moved: cont=%.1f (want %.1f) fixed=%.1f (want %.1f)",
				sideCont.TopLeft.X, origContX, fixedChild.TopLeft.X, origFixedX)
		}
	})

	t.Run("non-fixed nodes inside pinned outer container still move together", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		g.CellSize = 20

		outer := layoutgraph.NewNode(10, 480, 320)
		outer.SetContainer(true)
		outer.TopLeft = geo.NewPoint(0, 0)
		outer.FixedTopLeft = geo.NewPoint(0, 0)

		back := layoutgraph.NewNode(1, 60, 60)
		back.TopLeft = geo.NewPoint(60, 60)
		mid := layoutgraph.NewNode(2, 60, 60)
		mid.TopLeft = geo.NewPoint(140, 60)
		front := layoutgraph.NewNode(3, 60, 60)
		front.TopLeft = geo.NewPoint(360, 60)
		side := layoutgraph.NewNode(4, 60, 60)
		side.TopLeft = geo.NewPoint(140, 200)

		for _, n := range []*layoutgraph.Node{outer, back, mid, front, side} {
			g.AddNode(n)
		}
		g.AddNodeToContainer(nil, outer)
		g.AddNodeToContainer(outer, back)
		g.AddNodeToContainer(outer, mid)
		g.AddNodeToContainer(outer, front)
		g.AddNodeToContainer(outer, side)

		g.Connect(back, mid)
		g.Connect(mid, front)
		g.Connect(mid, side)

		moved := runEquidistanceHorizontal(t, g, mid)
		if !moved {
			t.Fatal("expected mid and side to move together inside pinned outer container")
		}
		if mid.TopLeft.X != 210 || side.TopLeft.X != 210 {
			t.Fatalf("got mid.X=%.1f side.X=%.1f, want both 210.0", mid.TopLeft.X, side.TopLeft.X)
		}
		if outer.TopLeft.X != 0 || outer.TopLeft.Y != 0 {
			t.Fatalf("pinned outer container moved to (%.1f, %.1f)", outer.TopLeft.X, outer.TopLeft.Y)
		}
	})

	t.Run("promoted container with FixedTopLeft does not move", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		g.CellSize = 20

		back := layoutgraph.NewNode(1, 60, 60)
		back.TopLeft = geo.NewPoint(0, 100)
		midCont := layoutgraph.NewNode(2, 160, 160)
		midCont.SetContainer(true)
		midCont.TopLeft = geo.NewPoint(80, 50)
		midCont.FixedTopLeft = geo.NewPoint(80, 50)
		mid := layoutgraph.NewNode(3, 40, 40)
		mid.TopLeft = geo.NewPoint(140, 110)
		front := layoutgraph.NewNode(4, 60, 60)
		front.TopLeft = geo.NewPoint(340, 100)

		for _, n := range []*layoutgraph.Node{back, midCont, mid, front} {
			g.AddNode(n)
		}
		g.AddNodeToContainer(nil, back)
		g.AddNodeToContainer(nil, midCont)
		g.AddNodeToContainer(midCont, mid)
		g.AddNodeToContainer(nil, front)

		g.Connect(back, mid)
		g.Connect(mid, front)

		if moved := runEquidistanceHorizontal(t, g, mid); moved {
			t.Fatal("expected fixed promoted container not to move")
		}
		if midCont.TopLeft.X != 80 || mid.TopLeft.X != 140 {
			t.Fatalf("fixed promoted container moved: cont=%.1f mid=%.1f", midCont.TopLeft.X, mid.TopLeft.X)
		}
	})
}
