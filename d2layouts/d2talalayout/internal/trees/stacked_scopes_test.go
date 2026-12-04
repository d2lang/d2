package trees

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
)

// hubWithBranches builds a hub with one branch per arrowhead. Each branch is a
// parent with two leaves, and its connection ends in that arrowhead at the hub.
// With core, the hub also sits on a cycle of two other shapes, so its tree is
// not isolated.
func hubWithBranches(t *testing.T, arrowheads []layoutgraph.Arrowhead, core bool) *layoutgraph.Graph {
	t.Helper()
	g := layoutgraph.NewGraph()
	id := 0
	add := func() *layoutgraph.Node {
		id++
		n := makeNode(id)
		g.AddNewNodeToContainer(nil, n)
		return n
	}
	hub := add()
	for _, arrowhead := range arrowheads {
		parent := add()
		e := g.Connect(parent, hub)
		e.TargetArrowhead = arrowhead
		for range 2 {
			g.Connect(add(), parent).TargetArrowhead = layoutgraph.TriangleArrowhead
		}
	}
	if core {
		a, b := add(), add()
		g.Connect(hub, a)
		g.Connect(a, b)
		g.Connect(b, hub)
	}
	ctx := withTestLogger(context.Background(), t)
	if err := Preprocess(ctx, g); err != nil {
		t.Fatal(err)
	}
	if len(g.Trees[hub]) != len(arrowheads) {
		t.Fatalf("the hub has %d tree roots, want one per branch (%d)", len(g.Trees[hub]), len(arrowheads))
	}
	return g
}

// A root has four sides for the groups of its isolated tree, a group being the
// branches that end in the same arrowhead there. A fifth group is stacked
// behind another.
func TestStackedTreeScopes(t *testing.T) {
	five := []layoutgraph.Arrowhead{"circle", "diamond", "box", "cf-one", "cf-many"}
	for _, tc := range []struct {
		name       string
		arrowheads []layoutgraph.Arrowhead
		core       bool
		stacked    bool
	}{
		{name: "five arrowheads", arrowheads: five, stacked: true},
		{name: "four arrowheads", arrowheads: five[:4]},
		{name: "five branches with two arrowheads", arrowheads: []layoutgraph.Arrowhead{"circle", "circle", "box", "box", "circle"}},
		{name: "five arrowheads on a hub with other connections", arrowheads: five, core: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := hubWithBranches(t, tc.arrowheads, tc.core)
			scopes, err := StackedTreeScopes(context.Background(), g)
			if err != nil {
				t.Fatal(err)
			}
			if tc.stacked && (len(scopes) != 1 || scopes[0] != nil) {
				t.Fatalf("stacked scopes %v, want the root scope", scopes)
			}
			if !tc.stacked && len(scopes) != 0 {
				t.Fatalf("stacked scopes %v, want none", scopes)
			}
		})
	}
}
