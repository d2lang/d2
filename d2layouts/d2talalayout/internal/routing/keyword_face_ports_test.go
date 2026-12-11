package routing

import (
	"context"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestAddKeywordHierarchyFacePorts(t *testing.T) {
	makeGraph := func(keyword bool) (*layoutgraph.Graph, *layoutgraph.Node) {
		g := layoutgraph.NewGraph()
		g.RootHierarchyKeyword = keyword
		g.IsRootHierarchy = keyword
		g.Directions[nil] = geo.Bottom

		hub := layoutgraph.NewNode(1, 240, 44)
		hub.TopLeft = geo.NewPoint(0, 0)
		g.AddNode(hub)
		for i := 0; i < 6; i++ {
			leaf := layoutgraph.NewNode(layoutgraph.EntityID(i+2), 60, 44)
			leaf.TopLeft = geo.NewPoint(float64(i*80), 160)
			g.AddNode(leaf)
			e := g.Connect(hub, leaf)
			e.TargetArrowhead = layoutgraph.TriangleArrowhead
		}
		return g, hub
	}

	// Without WithKeywordFacePorts, standard 12 snap points are used.
	g1, hub1 := makeGraph(true)
	ovg1 := NewOVG(g1.Nodes)
	guard1, err := newOVGBuildGuard(context.Background(), defaultOVGBuildLimits())
	if err != nil {
		t.Fatal(err)
	}
	if err := ovg1.addPorts(g1, guard1); err != nil {
		t.Fatal(err)
	}
	if got := len(ovg1.Ports[hub1]); got != 12 {
		t.Fatalf("without WithKeywordFacePorts got %d ports, want 12", got)
	}

	// With WithKeywordFacePorts on a keyworded scope, flow faces get 6 ports each (6+6+3+3 = 18).
	g2, hub2 := makeGraph(true)
	ovg2 := NewOVG(g2.Nodes)
	guard2, err := newOVGBuildGuard(WithKeywordFacePorts(context.Background()), defaultOVGBuildLimits())
	if err != nil {
		t.Fatal(err)
	}
	if err := ovg2.addPorts(g2, guard2); err != nil {
		t.Fatal(err)
	}
	if got := len(ovg2.Ports[hub2]); got != 18 {
		t.Fatalf("with WithKeywordFacePorts got %d ports, want 18", got)
	}

	// Non-keyword scope ignores WithKeywordFacePorts.
	g3, hub3 := makeGraph(false)
	ovg3 := NewOVG(g3.Nodes)
	guard3, err := newOVGBuildGuard(WithKeywordFacePorts(context.Background()), defaultOVGBuildLimits())
	if err != nil {
		t.Fatal(err)
	}
	if err := ovg3.addPorts(g3, guard3); err != nil {
		t.Fatal(err)
	}
	if got := len(ovg3.Ports[hub3]); got != 12 {
		t.Fatalf("non-keyword scope with WithKeywordFacePorts got %d ports, want 12", got)
	}
}
