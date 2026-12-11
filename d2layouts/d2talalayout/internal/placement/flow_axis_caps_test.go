package placement

import (
	"context"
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

	// A narrow 3-outgoing leaf in a vertical keyword scope (edgesPerSide == 1,
	// flowFace == 3) still receives a cross-flow cap so its 3 ports sit spaced apart.
	gNarrow := layoutgraph.NewGraph()
	gNarrow.RootHierarchyKeyword = true
	gNarrow.IsRootHierarchy = true
	gNarrow.Directions[nil] = geo.Bottom
	src := layoutgraph.NewNode(10, 38, 44)
	gNarrow.AddNode(src)
	for i := 0; i < 3; i++ {
		dst := layoutgraph.NewNode(layoutgraph.EntityID(20+i), 38, 44)
		gNarrow.AddNode(dst)
		e := gNarrow.Connect(src, dst)
		e.TargetArrowhead = layoutgraph.TriangleArrowhead
	}
	nc, ok := KeywordFlowAxisCaps(gNarrow)[src.ID]
	if !ok || nc.Width < 88 || nc.Height != 44 || !nc.KeepFontSize {
		t.Fatalf("expected narrow 3-port leaf to widen to >=88x44 keeping font, got ok=%v cap=%+v", ok, nc)
	}
}

func TestPrescaleCapsContext(t *testing.T) {
	if got := PrescaleCapsFromContext(context.Background()); got != nil {
		t.Fatalf("expected nil caps on bare context, got %v", got)
	}
	if got := WithPrescaleCaps(context.Background(), nil); PrescaleCapsFromContext(got) != nil {
		t.Fatal("expected empty caps not to attach context value")
	}
	want := map[layoutgraph.EntityID]AxisPrescale{
		7: {Width: 120, Height: 44, KeepFontSize: true},
	}
	ctx := WithPrescaleCaps(context.Background(), want)
	got := PrescaleCapsFromContext(ctx)
	if len(got) != 1 || got[7] != want[7] {
		t.Fatalf("PrescaleCapsFromContext got %+v, want %+v", got, want)
	}
}
