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

	// With WithKeywordFacePorts on a keyworded scope, the outgoing Bottom face
	// gets 6 evenly spaced ports, the unused Top face keeps 3 standard ports,
	// and the thin perpendicular side walls on this >=5-port mega-hub keep 1
	// center port each (6 + 3 + 1 + 1 = 11).
	g2, hub2 := makeGraph(true)
	ovg2 := NewOVG(g2.Nodes)
	guard2, err := newOVGBuildGuard(WithKeywordFacePorts(context.Background()), defaultOVGBuildLimits())
	if err != nil {
		t.Fatal(err)
	}
	if err := ovg2.addPorts(g2, guard2); err != nil {
		t.Fatal(err)
	}
	if got := len(ovg2.Ports[hub2]); got != 11 {
		t.Fatalf("with WithKeywordFacePorts got %d ports, want 11", got)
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

	// Directional per-face counts on a 1-in/3-out node: outgoing Bottom face
	// gets 3 evenly spaced ports (>= 24px pitch), incoming Top face keeps 3
	// standard ports, and side walls keep all 3 ports since max flow-face < 5
	// (3 + 3 + 3 + 3 = 12).
	g4 := layoutgraph.NewGraph()
	g4.RootHierarchyKeyword = true
	g4.IsRootHierarchy = true
	g4.Directions[nil] = geo.Bottom
	parent := layoutgraph.NewNode(1, 60, 44)
	parent.TopLeft = geo.NewPoint(100, 0)
	mid := layoutgraph.NewNode(2, 96, 44)
	mid.TopLeft = geo.NewPoint(80, 120)
	g4.AddNode(parent)
	g4.AddNode(mid)
	eIn := g4.Connect(parent, mid)
	eIn.TargetArrowhead = layoutgraph.TriangleArrowhead
	for i := 0; i < 3; i++ {
		child := layoutgraph.NewNode(layoutgraph.EntityID(i+3), 60, 44)
		child.TopLeft = geo.NewPoint(float64(i*90), 240)
		g4.AddNode(child)
		eOut := g4.Connect(mid, child)
		eOut.TargetArrowhead = layoutgraph.TriangleArrowhead
	}
	ovg4 := NewOVG(g4.Nodes)
	guard4, err := newOVGBuildGuard(WithKeywordFacePorts(context.Background()), defaultOVGBuildLimits())
	if err != nil {
		t.Fatal(err)
	}
	if err := ovg4.addPorts(g4, guard4); err != nil {
		t.Fatal(err)
	}
	if got := len(ovg4.Ports[mid]); got != 12 {
		t.Fatalf("1-in/3-out keyword node got %d ports, want 12", got)
	}
	var botXs []float64
	for _, p := range ovg4.Ports[mid] {
		if p.Y == mid.TopLeft.Y+mid.Height {
			botXs = append(botXs, p.X)
		}
	}
	if len(botXs) != 3 {
		t.Fatalf("expected 3 bottom ports on 1-in/3-out node, got %d (%v)", len(botXs), botXs)
	}
	if gap := botXs[1] - botXs[0]; gap < 24 {
		t.Fatalf("expected >= 24px port pitch on bottom face, got %.1f (%v)", gap, botXs)
	}
}
