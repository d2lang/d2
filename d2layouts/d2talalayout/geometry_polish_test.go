package d2talalayout

import (
	"math"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/nodeshape"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
)

func TestGeometryPolishBusBarPostRelayoutAndPeripheralGaps(t *testing.T) {
	t.Parallel()

	const dsl = `
hub: Controller {
  a: Alpha
  b: Beta
  c: Gamma
  a -- b
  b -- c
}
bus: Shared Memory Bus
hub.a -- bus
hub.b -- bus
hub.c -- bus
ext: External Clock
hub.c -- ext
`
	g, _, err := compileDefaultTALANatural(t, t.Context(), dsl)
	if err != nil {
		t.Fatalf("compile failed: %v", err)
	}
	lg := layoutgraph.NewGraph()
	if _, err := translateGraph(t.Context(), g, lg, true); err != nil {
		t.Fatalf("translateGraph failed: %v", err)
	}
	metrics, err := quality.Inspect(t.Context(), lg)
	if err != nil {
		t.Fatalf("quality.Inspect failed: %v", err)
	}
	if metrics.NodeOverlaps != 0 || metrics.RouteObstructions != 0 || metrics.TextOcclusions != 0 {
		t.Fatalf("unexpected defects: overlaps=%d obstructions=%d occlusions=%d",
			metrics.NodeOverlaps, metrics.RouteObstructions, metrics.TextOcclusions)
	}
	if metrics.Crossings != 0 {
		t.Fatalf("expected 0 crossings, got %.1f", metrics.Crossings)
	}

	byID := make(map[string]*d2graph.Object, len(g.Objects))
	for _, o := range g.Objects {
		byID[o.AbsID()] = o
	}
	hub, ext := byID["hub"], byID["ext"]
	if hub == nil || ext == nil {
		t.Fatalf("missing hub or ext")
	}
	gapX := math.Max(0, math.Max(ext.TopLeft.X-(hub.TopLeft.X+hub.Width), hub.TopLeft.X-(ext.TopLeft.X+ext.Width)))
	gapY := math.Max(0, math.Max(ext.TopLeft.Y-(hub.TopLeft.Y+hub.Height), hub.TopLeft.Y-(ext.TopLeft.Y+ext.Height)))
	gap := math.Hypot(gapX, gapY)
	if gap > 120 {
		t.Fatalf("expected compacted peripheral gap <= 120, got %.1f (hub=%v ext=%v)", gap, geo.NewBox(hub.TopLeft, hub.Width, hub.Height), geo.NewBox(ext.TopLeft, ext.Width, ext.Height))
	}
}

func TestCompactOuterPeripheralGapsGuards(t *testing.T) {
	t.Parallel()

	makePair := func(doubleArrow bool, tween bool) *layoutgraph.Graph {
		g := layoutgraph.NewGraph()
		g.IsTweenSample = tween
		a := g.AddNode(layoutgraph.NewNode(1, 100, 60))
		a.TopLeft = geo.NewPoint(0, 0)
		var ok bool
		a.Shape, _, ok = nodeshape.New(shape.SQUARE_TYPE, geo.NewBox(a.TopLeft, a.Width, a.Height))
		if !ok {
			t.Fatalf("failed to build shape for a")
		}
		b := g.AddNode(layoutgraph.NewNode(2, 100, 60))
		b.TopLeft = geo.NewPoint(300, 0)
		b.Shape, _, ok = nodeshape.New(shape.SQUARE_TYPE, geo.NewBox(b.TopLeft, b.Width, b.Height))
		if !ok {
			t.Fatalf("failed to build shape for b")
		}
		e := g.Connect(a, b)
		e.Points = []*geo.Point{geo.NewPoint(100, 30), geo.NewPoint(300, 30)}
		if doubleArrow {
			e.SourceArrowhead = layoutgraph.TriangleArrowhead
			e.TargetArrowhead = layoutgraph.TriangleArrowhead
		}
		return g
	}

	// Tween samples must not be compacted.
	tweenG := makePair(false, true)
	gotTween, err := engine.CompactOuterPeripheralGaps(t.Context(), tweenG)
	if err != nil {
		t.Fatalf("CompactOuterPeripheralGaps tween error: %v", err)
	}
	if gotTween != tweenG {
		t.Fatalf("expected tween sample graph to return incumbent unchanged")
	}

	// Plain straight link compacts 200px gap down to 64px.
	plainG := makePair(false, false)
	gotPlain, err := engine.CompactOuterPeripheralGaps(t.Context(), plainG)
	if err != nil {
		t.Fatalf("CompactOuterPeripheralGaps plain error: %v", err)
	}
	gapPlain := gotPlain.Nodes[1].TopLeft.X - (gotPlain.Nodes[0].TopLeft.X + gotPlain.Nodes[0].Width)
	if math.Abs(gapPlain-64) > 1 {
		t.Fatalf("expected compacted plain gap 64, got %.1f", gapPlain)
	}

	// Double-ended arrow retains 80px breathing room.
	dblG := makePair(true, false)
	gotDbl, err := engine.CompactOuterPeripheralGaps(t.Context(), dblG)
	if err != nil {
		t.Fatalf("CompactOuterPeripheralGaps double-arrow error: %v", err)
	}
	gapDbl := gotDbl.Nodes[1].TopLeft.X - (gotDbl.Nodes[0].TopLeft.X + gotDbl.Nodes[0].Width)
	if math.Abs(gapDbl-80) > 1 {
		t.Fatalf("expected compacted double-arrow gap 80, got %.1f", gapDbl)
	}

	// Explicitly directed root layouts keep their authored rank spacing.
	dirG := makePair(false, false)
	dirG.Directions[nil] = geo.Right
	gotDir, err := engine.CompactOuterPeripheralGaps(t.Context(), dirG)
	if err != nil {
		t.Fatalf("CompactOuterPeripheralGaps directed error: %v", err)
	}
	if gotDir != dirG {
		t.Fatalf("expected directed root graph to skip peripheral gap sliding")
	}
}

func TestGeometryPolishPreservesNonRectangularBaselinePeers(t *testing.T) {
	t.Parallel()

	const dsl = `
box: System {
  a: Alpha
  b: Beta { shape: diamond }
  c: Gamma
  a -- b
  a -- c
}
`
	g, _, err := compileDefaultTALANatural(t, t.Context(), dsl)
	if err != nil {
		t.Fatalf("compile failed: %v", err)
	}
	lg := layoutgraph.NewGraph()
	if _, err := translateGraph(t.Context(), g, lg, true); err != nil {
		t.Fatalf("translateGraph failed: %v", err)
	}
	metrics, err := quality.Inspect(t.Context(), lg)
	if err != nil {
		t.Fatalf("quality.Inspect failed: %v", err)
	}
	if metrics.NodeOverlaps != 0 || metrics.RouteObstructions != 0 || metrics.TextOcclusions != 0 {
		t.Fatalf("unexpected defects with diamond peer: overlaps=%d obstructions=%d occlusions=%d",
			metrics.NodeOverlaps, metrics.RouteObstructions, metrics.TextOcclusions)
	}
}
