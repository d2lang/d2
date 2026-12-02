package trees

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/shape"
)

func addRootNode(g *layoutgraph.Graph, id layoutgraph.EntityID, w, h float64, shapeType string) *layoutgraph.Node {
	n := layoutgraph.NewNode(id, w, h)
	if shapeType != "" {
		n.SetShape(shapeType)
	}
	g.AddNewNodeToContainer(nil, n)
	return n
}

func connectDirected(g *layoutgraph.Graph, from, to *layoutgraph.Node) {
	e := layoutgraph.NewEdge(from, to)
	e.TargetArrowhead = layoutgraph.TriangleArrowhead
	from.Edges = append(from.Edges, e)
	to.Edges = append(to.Edges, e)
	g.AddEdge(e)
}

func TestExtractTreesKeepsFourCornerDiamondBranchesOutOfSinglePortBus(t *testing.T) {
	ctx := context.Background()

	t.Run("4-degree diamond keeps direct branches in main graph while subtrees below extract", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		req := addRootNode(g, 1, 100, 50, "")
		hub := addRootNode(g, 2, 180, 90, shape.DIAMOND_TYPE)
		b1 := addRootNode(g, 3, 100, 50, "")
		b2 := addRootNode(g, 4, 100, 50, "")
		b3 := addRootNode(g, 5, 100, 50, "")
		connectDirected(g, req, hub)
		connectDirected(g, hub, b1)
		connectDirected(g, hub, b2)
		connectDirected(g, hub, b3)

		// Add a branching subtree hanging off b2; it should still extract under b2.
		sub := addRootNode(g, 9, 80, 40, "")
		connectDirected(g, b2, sub)
		for i := range 3 {
			leaf := addRootNode(g, layoutgraph.EntityID(10+i), 80, 40, "")
			connectDirected(g, sub, leaf)
		}

		if err := Preprocess(ctx, g); err != nil {
			t.Fatalf("Preprocess: %v", err)
		}
		if len(g.Trees[hub]) != 0 {
			t.Fatalf("expected 4-degree diamond hub to have 0 collapsed tree roots, got %d", len(g.Trees[hub]))
		}
		if len(g.Trees[b2]) != 1 || len(g.Trees[b2][0].Children) != 3 {
			t.Fatalf("expected branching subtree below diamond child b2 to extract, got %+v", g.Trees[b2])
		}
	})

	t.Run("high-degree diamond star (>4 edges) still extracts as tree", func(t *testing.T) {
		g := layoutgraph.NewGraph()
		req := addRootNode(g, 1, 100, 50, "")
		hub := addRootNode(g, 2, 180, 90, shape.DIAMOND_TYPE)
		connectDirected(g, req, hub)
		for i := range 5 {
			leaf := addRootNode(g, layoutgraph.EntityID(10+i), 80, 40, "")
			connectDirected(g, hub, leaf)
		}
		if err := Preprocess(ctx, g); err != nil {
			t.Fatalf("Preprocess: %v", err)
		}
		if len(g.Trees) == 0 {
			t.Fatalf("expected 6-degree diamond star to extract as a tree")
		}
	})
}
