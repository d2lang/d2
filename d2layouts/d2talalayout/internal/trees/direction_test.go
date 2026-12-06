package trees

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
)

func TestTreeEdgeDirectionOwnsPolicy(t *testing.T) {
	from := layoutgraph.NewNode(1, 10, 10)
	to := layoutgraph.NewNode(2, 10, 10)
	edge := layoutgraph.NewEdge(from, to)

	if got := treeEdgeDirection(from, edge); got != Undirected {
		t.Fatalf("undirected direction = %v, want %v", got, Undirected)
	}
	edge.TargetArrowhead = layoutgraph.TriangleArrowhead
	if got := treeEdgeDirection(from, edge); got != Outwards {
		t.Fatalf("outward direction = %v, want %v", got, Outwards)
	}
	if got := treeEdgeDirection(to, edge); got != Inwards {
		t.Fatalf("inward direction = %v, want %v", got, Inwards)
	}
	edge.SourceArrowhead = layoutgraph.TriangleArrowhead
	if got := treeEdgeDirection(from, edge); got != Bidirectional {
		t.Fatalf("bidirectional direction = %v, want %v", got, Bidirectional)
	}
}

func TestPlaceTreeFavorsUpstreamSideForUnfixedIncomingBranch(t *testing.T) {
	t.Parallel()

	placeWithDirection := func(incoming bool) geo.Orientation {
		g := layoutgraph.NewGraph()
		g.Directions[nil] = geo.Right

		// Build a non-isolated root (hub connected to anchor) without FixedTopLeft,
		// plus a tree branch that is either incoming (branch -> hub) or outgoing
		// (hub -> branch).
		hub := layoutgraph.NewNode(1, 80, 50)
		hub.TopLeft = geo.NewPoint(400, 200)
		anchor := layoutgraph.NewNode(2, 80, 50)
		anchor.TopLeft = geo.NewPoint(400, 420)
		branch := layoutgraph.NewNode(3, 80, 50)
		branch.TopLeft = geo.NewPoint(0, 0)
		g.AddNewNodeToContainer(nil, hub)
		g.AddNewNodeToContainer(nil, anchor)
		g.AddNewNodeToContainer(nil, branch)

		// Extra edge makes hub non-isolated (isIsolatedTree == false).
		g.Connect(hub, anchor)

		var sentinel *layoutgraph.Edge
		if incoming {
			sentinel = g.Connect(branch, hub)
		} else {
			sentinel = g.Connect(hub, branch)
		}
		sentinel.SourceArrowhead = layoutgraph.NoArrowhead
		sentinel.TargetArrowhead = layoutgraph.TriangleArrowhead

		// Disconnect branch as PreprocessTrees would before calling placeTree.
		g.Disconnect(sentinel)
		g.RemoveNode(branch)

		childTree := &layoutgraph.Tree{Node: branch, SentinelEdge: sentinel}
		rootTree := &layoutgraph.Tree{Node: hub, Children: []*layoutgraph.Tree{childTree}}
		childTree.Parent = rootTree

		guard, err := limits.NewWorkGuard(t.Context(), "test-tree-dir", limits.MaxEngineWorkUnits)
		if err != nil {
			t.Fatal(err)
		}
		orient, err := placeTree(t.Context(), g, rootTree, nil, nil, nil, guard)
		if err != nil {
			t.Fatal(err)
		}
		return orient
	}

	if got := placeWithDirection(true); got != geo.Left {
		t.Fatalf("unfixed non-isolated incoming tree under direction: right placed at %v, want %v (upstream)", got, geo.Left)
	}
	if got := placeWithDirection(false); got != geo.Right {
		t.Fatalf("unfixed non-isolated outgoing tree under direction: right placed at %v, want %v (downstream)", got, geo.Right)
	}
}
