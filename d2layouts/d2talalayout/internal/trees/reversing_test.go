package trees

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
)

func TestReversingTreeBranchNotMergedIntoInvertedRoot(t *testing.T) {
	// Graph: c1 -> b1 -> r <- b3, b2 -> r, b2 -> c2.
	// Branch b2 reverses direction (b2 -> r is Outwards, b2 -> c2 is Inwards),
	// so handleTreeSubgraph must keep r as rootSentinel rather than promoting c2.
	g := layoutgraph.NewGraph()
	nodes := make(map[string]*layoutgraph.Node)
	for i, name := range []string{"c1", "b1", "r", "b3", "b2", "c2"} {
		n := makeNode(i + 1)
		g.AddNewNodeToContainer(nil, n)
		nodes[name] = n
	}
	connect := func(from, to string) {
		e := g.Connect(nodes[from], nodes[to])
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
	}
	connect("c1", "b1")
	connect("b1", "r")
	connect("b3", "r")
	connect("b2", "r")
	connect("b2", "c2")

	ctx := withTestLogger(context.Background(), t)
	g.Trees = mustExtractTrees(t, ctx, g)

	if len(g.Nodes) != 1 || g.Nodes[0] != nodes["r"] {
		t.Fatalf("expected rootSentinel r to remain the sole root node, got %v", g.Nodes)
	}
	if len(g.Trees[nodes["r"]]) != 3 {
		t.Fatalf("expected r to keep 3 branches [b3, b1, b2], got %d", len(g.Trees[nodes["r"]]))
	}

	scopes, err := ReversingTreeScopes(context.Background(), g)
	if err != nil {
		t.Fatal(err)
	}
	if len(scopes) != 1 || scopes[0] != nil {
		t.Fatalf("ReversingTreeScopes = %v, want [nil]", scopes)
	}
}

func TestReversingTreeScopesIgnoresMonotonicTrees(t *testing.T) {
	// Monotonic tree: 0 -> 1 -> 4 <- 5 <- 6, 4 -> 3 -> 2 (merges cleanly into root 2).
	g, _ := createDirectedGraph3()
	ctx := withTestLogger(context.Background(), t)
	g.Trees = mustExtractTrees(t, ctx, g)

	scopes, err := ReversingTreeScopes(context.Background(), g)
	if err != nil {
		t.Fatal(err)
	}
	if len(scopes) != 0 {
		t.Fatalf("ReversingTreeScopes on monotonic tree = %v, want empty", scopes)
	}
}
