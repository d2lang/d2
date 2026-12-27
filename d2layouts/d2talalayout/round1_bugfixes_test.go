package d2talalayout

import (
	"context"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/shape"
	"github.com/d2lang/d2/lib/textmeasure"
)

func compileAuditGraph(t *testing.T, src string) *layoutgraph.Graph {
	t.Helper()
	ruler, err := textmeasure.NewRuler()
	if err != nil {
		t.Fatal(err)
	}
	g, _, err := d2compiler.Compile("", strings.NewReader(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.SetDimensions(nil, ruler, nil, nil); err != nil {
		t.Fatal(err)
	}
	tg := layoutgraph.NewGraph()
	if _, err := translateGraph(t.Context(), g, tg, false); err != nil {
		t.Fatal(err)
	}
	return tg
}

// Regression test for #3294: grouping.Cleanup previously left retired sequence
// vessels (with Graph == nil and unpadded TopLeft) inside Hierarchy.Levels(),
// causing a nil-pointer panic in addDirectedFacePorts and 1000px OVG corruption.
func TestRankedStepRunCleanupTransfersHierarchy(t *testing.T) {
	src := `
direction: right
c: {
  layout: hierarchical
  direction: right
  s1: {shape: step}
  s2: {shape: step}
  s1 -> s2
  a -> s1
  s2 -> b
  a -> m -> b
}
x -> y -> z
`
	tg := compileAuditGraph(t, src)
	ctx := routing.WithDirectedFacePorts(context.Background())
	res, err := engine.Layout(ctx, tg, engine.LayoutOptions{Seed: 1})
	if err != nil {
		t.Fatalf("engine.Layout with directed face ports failed: %v", err)
	}
	seen := map[*layoutgraph.Hierarchy]bool{}
	liveStepsInHierarchy := 0
	for _, node := range res.Nodes {
		if node.Hierarchy == nil {
			continue
		}
		if node.ShapeType() == shape.STEP_TYPE {
			liveStepsInHierarchy++
		}
		if seen[node.Hierarchy] {
			continue
		}
		seen[node.Hierarchy] = true
		for member := range node.Hierarchy.Levels() {
			if member.Graph == nil {
				t.Fatalf("retired sequence vessel %d (Graph == nil) still dangling in Hierarchy.Levels()", member.ID)
			}
		}
	}
	if liveStepsInHierarchy != 2 {
		t.Fatalf("expected 2 live step nodes in hierarchy after Cleanup, got %d", liveStepsInHierarchy)
	}
}

// Regression test for #3293 and #3290: root shape: HIERARCHY is matched
// case-insensitively like non-root shapes, and refinementShapeStyle treats
// square and mixed-case hierarchy shapes as rectangles (stripping default
// border-radius 6).
func TestRootHierarchyCaseInsensitiveAndSquareRadius(t *testing.T) {
	g, _ := newD2TransactionGraph(false)
	g.Root.Shape.Value = "HIERARCHY"
	g.Objects[0].Shape.Value = "SQUARE"
	g.Objects[0].Style.BorderRadius = &d2graph.Scalar{Value: "6"}
	g.Objects[1].Shape.Value = "HIERARCHY"
	g.Objects[1].Style.BorderRadius = &d2graph.Scalar{Value: "6"}

	talaGraph := layoutgraph.NewGraph()
	if _, err := translateGraph(t.Context(), g, talaGraph, false); err != nil {
		t.Fatal(err)
	}
	if !talaGraph.IsRootHierarchy || !talaGraph.RootHierarchyKeyword || !talaGraph.RootKeepsDirection {
		t.Fatalf("root uppercase HIERARCHY = force:%v kw:%v keeps:%v",
			talaGraph.IsRootHierarchy, talaGraph.RootHierarchyKeyword, talaGraph.RootKeepsDirection)
	}
	for _, o := range g.Objects[:2] {
		st := refinementShapeStyle(g, o)
		if st.BorderRadius != nil {
			t.Fatalf("shape %q default refinement border-radius = %v, want nil (stripped default 6)", o.Shape.Value, st.BorderRadius)
		}
	}
}

// Regression test for #3296: SidewaysTables must not permanently mutate
// RootKeepsDirection or Node.KeepsDirection on returned candidate graphs, and
// validateLayoutResultMetadata must detect KeepsDirection mutations.
func TestSidewaysTablesPreservesKeepsDirection(t *testing.T) {
	src := `
direction: down
t1: {shape: sql-table; id: int; ref: int}
t2: {shape: sql-table; id: int}
a -> t1
t1.ref -> t2.id
t2 -> b
`
	orig := compileAuditGraph(t, src)
	placed := compileAuditGraph(t, src)
	if _, err := engine.Layout(context.Background(), placed, engine.LayoutOptions{Seed: 1}); err != nil {
		t.Fatal(err)
	}
	order := map[layoutgraph.EntityID]int{}
	for i, n := range orig.Nodes {
		order[n.ID] = i
	}
	cand, err := engine.DirectedScopeCandidate(context.Background(), orig, placed, order, nil, engine.DirectedCandidateOptions{
		SidewaysTables: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if cand == nil {
		t.Fatal("expected non-nil candidate")
	}
	if !cand.RootKeepsDirection {
		t.Fatalf("DirectedScopeCandidate(SidewaysTables:true) permanently cleared RootKeepsDirection")
	}

	// Verify validateLayoutResultMetadata rejects mutated RootKeepsDirection and Node.KeepsDirection.
	mutated := compileAuditGraph(t, "direction: down\nc: {direction: down; a -> b}\n")
	baseline := compileAuditGraph(t, "direction: down\nc: {direction: down; a -> b}\n")
	mutated.RootKeepsDirection = false
	if err := validateLayoutResultMetadata(t.Context(), baseline, mutated, nil); err == nil {
		t.Fatalf("expected validateLayoutResultMetadata to reject mutated RootKeepsDirection")
	}
	mutated.RootKeepsDirection = true
	for _, n := range mutated.Nodes {
		if n.KeepsDirection {
			n.KeepsDirection = false
			break
		}
	}
	if err := validateLayoutResultMetadata(t.Context(), baseline, mutated, nil); err == nil {
		t.Fatalf("expected validateLayoutResultMetadata to reject mutated Node.KeepsDirection")
	}
}

// Regression test for #3298: rankedScopeCaps must never inflate a node wider
// than its current dimensions and must preserve horizontal oval aspect ratio.
func TestRankedScopeCapsClampsAndPreservesOval(t *testing.T) {
	g := layoutgraph.NewGraph()
	g.RootHierarchyKeyword = true
	g.IsRootHierarchy = true
	g.Directions[nil] = geo.Bottom

	hub := layoutgraph.NewNode(1, 120, 120)
	hub.TopLeft = geo.NewPoint(0, 0)
	g.AddNode(hub)
	for i := 0; i < 8; i++ {
		child := layoutgraph.NewNode(layoutgraph.EntityID(i+2), 60, 44)
		child.TopLeft = geo.NewPoint(float64(i*80), 200)
		g.AddNode(child)
		g.Connect(hub, child).TargetArrowhead = layoutgraph.TriangleArrowhead
	}
	origHub := layoutgraph.NewNode(1, 60, 44)
	w, h, ok := rankedScopeCaps(g, hub, origHub)
	if !ok {
		t.Fatalf("expected rankedScopeCaps to trim height on 120x120 hub")
	}
	if w > hub.Width+1e-6 || h > hub.Height+1e-6 {
		t.Fatalf("rankedScopeCaps inflated 120x120 hub to %.1fx%.1f", w, h)
	}

	// Horizontal oval in a horizontal scope must stay at least as wide as tall.
	gh := layoutgraph.NewGraph()
	gh.RootHierarchyKeyword = true
	gh.IsRootHierarchy = true
	gh.Directions[nil] = geo.Right
	oval := layoutgraph.NewNode(1, 160, 160)
	oval.SetShape(d2target.DSL_SHAPE_TO_SHAPE_TYPE[d2target.ShapeOval])
	oval.TopLeft = geo.NewPoint(0, 0)
	gh.AddNode(oval)
	for i := 0; i < 3; i++ {
		child := layoutgraph.NewNode(layoutgraph.EntityID(i+2), 60, 44)
		child.TopLeft = geo.NewPoint(250, float64(i*80))
		gh.AddNode(child)
		gh.Connect(oval, child).TargetArrowhead = layoutgraph.TriangleArrowhead
	}
	origOval := layoutgraph.NewNode(1, 100, 50)
	ow, oh, _ := rankedScopeCaps(gh, oval, origOval)
	if ow < oh-1e-6 {
		t.Fatalf("rankedScopeCaps turned horizontal oval into vertical pill: %.1fx%.1f", ow, oh)
	}
}

// Regression test for #3292: a single straight vertical edge whose wide label
// is blocked on both left and right sides must not enter solveStaggeredCentered.
func TestSingleEdgeFrameLabelSkipsStaggeredFallback(t *testing.T) {
	g := layoutgraph.NewGraph()
	frame := layoutgraph.NewNode(1, 160, 260)
	frame.TopLeft = geo.NewPoint(0, 0)
	g.AddNode(frame)

	a := layoutgraph.NewNode(2, 60, 44)
	a.Container = frame
	a.TopLeft = geo.NewPoint(50, 40)
	b := layoutgraph.NewNode(3, 60, 44)
	b.Container = frame
	b.TopLeft = geo.NewPoint(50, 170)
	g.AddNode(a)
	g.AddNode(b)

	// Place obstacles tightly on both sides of the vertical gap so neither right
	// nor left outside placement fits inside limitLo/limitHi.
	leftObs := layoutgraph.NewNode(4, 40, 44)
	leftObs.Container = frame
	leftObs.TopLeft = geo.NewPoint(2, 100)
	rightObs := layoutgraph.NewNode(5, 40, 44)
	rightObs.Container = frame
	rightObs.TopLeft = geo.NewPoint(118, 100)
	g.AddNode(leftObs)
	g.AddNode(rightObs)

	e := g.Connect(a, b)
	e.TargetArrowhead = layoutgraph.TriangleArrowhead
	e.Points = []*geo.Point{geo.NewPoint(80, 84), geo.NewPoint(80, 170)}
	e.Label = &layoutgraph.Label{Text: "a very long label that cannot fit", Width: 240, Height: 20}

	bundles := findCollidingVerticalBundles(g)
	for _, bundle := range bundles {
		if len(bundle.edges) == 1 && refineVerticalParallelBundle(g, bundle) {
			if len(e.Points) > 2 {
				t.Fatalf("single vertical edge was bent into %d points by staggered fallback", len(e.Points))
			}
		}
	}
}
