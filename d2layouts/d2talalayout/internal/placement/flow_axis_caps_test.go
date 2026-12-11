package placement

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestKeywordFlowAxisCaps(t *testing.T) {
	makeHubGraph := func(keyword bool, dir geo.Orientation) (*layoutgraph.Graph, *layoutgraph.Node) {
		g := layoutgraph.NewGraph()
		g.RootHierarchyKeyword = keyword
		g.IsRootHierarchy = keyword
		if dir != geo.NONE {
			g.Directions[nil] = dir
		}
		hub := layoutgraph.NewNode(1, 80, 44)
		g.AddNode(hub)
		for i := 0; i < 8; i++ {
			leaf := layoutgraph.NewNode(layoutgraph.EntityID(i+2), 60, 44)
			g.AddNode(leaf)
			e := g.Connect(hub, leaf)
			e.TargetArrowhead = layoutgraph.TriangleArrowhead
		}
		return g, hub
	}

	// Non-keyword scopes produce no flow-axis caps.
	gPlain, _ := makeHubGraph(false, geo.Bottom)
	if caps := KeywordFlowAxisCaps(gPlain); len(caps) != 0 {
		t.Fatalf("expected no caps without hierarchy keyword, got %d", len(caps))
	}

	// Vertical keyword scope expands Width and preserves measured Height.
	gVert, hubVert := makeHubGraph(true, geo.Bottom)
	vertCaps := KeywordFlowAxisCaps(gVert)
	vc, ok := vertCaps[hubVert.ID]
	if !ok {
		t.Fatal("expected vertical flow-axis cap for 8-edge hub")
	}
	if vc.Width <= hubVert.Width || vc.Height != hubVert.Height || !vc.KeepFontSize {
		t.Fatalf("unexpected vertical cap %+v for %gx%g hub", vc, hubVert.Width, hubVert.Height)
	}

	// Horizontal keyword scope expands Height and preserves measured Width.
	gHoriz, hubHoriz := makeHubGraph(true, geo.Right)
	horizCaps := KeywordFlowAxisCaps(gHoriz)
	hc, ok := horizCaps[hubHoriz.ID]
	if !ok {
		t.Fatal("expected horizontal flow-axis cap for 8-edge hub")
	}
	if hc.Height <= hubHoriz.Height || hc.Width != hubHoriz.Width || !hc.KeepFontSize {
		t.Fatalf("unexpected horizontal cap %+v for %gx%g hub", hc, hubHoriz.Width, hubHoriz.Height)
	}
}
