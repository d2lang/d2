package hierarchy

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
)

// Regression test for #3291: in makeAuthoringOrderDAGWeighted, neutral (<->)
// edges must not override written-order undirected (--) edges when a component
// has no one-way arrows.
func TestDirectedScopeWrittenOrderOutranksBidirectional(t *testing.T) {
	g := layoutgraph.NewGraph()
	g.RootHierarchyKeyword = true
	g.IsRootHierarchy = true
	g.Directions[nil] = geo.Bottom

	a := g.AddNode(layoutgraph.NewNode(1, 60, 44))
	b := g.AddNode(layoutgraph.NewNode(2, 60, 44))
	c := g.AddNode(layoutgraph.NewNode(3, 60, 44))

	e1 := g.Connect(a, b)
	e1.ID = 10
	e2 := g.Connect(b, c)
	e2.ID = 11
	e3 := g.Connect(c, a)
	e3.ID = 12
	e3.SourceArrowhead = layoutgraph.TriangleArrowhead
	e3.TargetArrowhead = layoutgraph.TriangleArrowhead

	ctx := WithWrittenOrder(context.Background(), g)
	guard, err := limits.NewWorkGuard(ctx, "TestDirectedScopeWrittenOrderOutranksBidirectional", limits.MaxEngineWorkUnits)
	if err != nil {
		t.Fatal(err)
	}
	placer := directedScopePlacer{
		g:     g,
		guard: guard,
	}
	h, ok, err := placer.rankDirectedComponentWeighted(ctx, g, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !ok || h == nil {
		t.Fatal("expected ranked hierarchy")
	}
	levels := h.Levels()
	if !(levels[a] < levels[b] && levels[b] < levels[c]) {
		t.Fatalf("expected a < b < c from written-order -- edges, got levels a=%d b=%d c=%d",
			levels[a], levels[b], levels[c])
	}
}

// Regression test for #3298: freeInterior.compact must never expand a container
// wider than alignment placed it.
func TestFreeInteriorCompactNeverExpands(t *testing.T) {
	n1 := layoutgraph.NewNode(1, 50, 40)
	n1.TopLeft = geo.NewPoint(100, 0)
	n2 := layoutgraph.NewNode(2, 50, 40)
	n2.TopLeft = geo.NewPoint(170, 0) // aligned span = 120px

	fi := freeInterior{
		shapes: []*layoutgraph.Node{n1, n2},
		left:   []float64{0, 300}, // initial row span = 350px (wider than aligned 120px)
	}
	fi.compact()
	if n1.TopLeft.X != 100 || n2.TopLeft.X != 170 {
		t.Fatalf("freeInterior.compact expanded tightly aligned shapes from [100,170] to [%.1f,%.1f]",
			n1.TopLeft.X, n2.TopLeft.X)
	}
}
