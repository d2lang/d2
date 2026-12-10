package d2talalayout

import (
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestRankedScopesProjectEdgesToChildren(t *testing.T) {
	_, input := directionTestInput(t, `direction: right
stage1: {a; b; c}
stage2: {d; e; f}
stage3: {g; h; i}
stage1.a -> stage2.d
stage1.b -> stage2.e
stage2.d -> stage3.g
stage1.a -> stage3.g
stage2.d -> stage2.e
stage2.f -> stage2.e
`)
	base, err := runLocalSeeds(t.Context(), input, []int64{1}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := rankedScopeTrial(t.Context(), input, base); ok || err != nil {
		t.Fatalf("clean root and independent internal arrivals should keep their placements: %v", err)
	}
	for _, e := range base.graph.Edges {
		if e.From.Container == e.To.Container && e.To.Container != nil && *e.To.Container.D2ID == "stage2" {
			detourScopeTestEdge(e)
			break
		}
	}
	trial, ok, err := rankedScopeTrial(t.Context(), input, base)
	if err != nil || !ok {
		t.Fatalf("no rank trial: %v", err)
	}
	if !trial.graph.IsRootHierarchy || input.graph.IsRootHierarchy {
		t.Fatal("converging cross-frame dependencies should rank the trial root")
	}
	// The trial ranks scopes the source does not mark. It must not claim
	// the keyword for them, so what the keyword alone turns on stays off.
	if trial.graph.HasHierarchyKeyword(nil) {
		t.Fatal("the trial set the hierarchy keyword on the root")
	}
	for _, n := range trial.graph.Nodes {
		if n.ForceHierarchy != (*n.D2ID == "stage2") {
			t.Fatalf("unexpected hierarchy flag for %s", *n.D2ID)
		}
		if trial.graph.HasHierarchyKeyword(n) {
			t.Fatalf("the trial set the hierarchy keyword on %s", *n.D2ID)
		}
	}
	restoreScopeHints(input, trial.graph)
	if err := validateLayoutResultMetadata(t.Context(), input.graph, trial.graph, nil); err != nil {
		t.Fatal(err)
	}
}

func TestPerpendicularScopesProtectAuthoredDirection(t *testing.T) {
	_, input := directionTestInput(t, `direction: right
p: {a -> b -> c}
q: {direction: left; a -> b -> c}
r: {a -> b -> c; c -> a}
outside -> p.b
outside -> q.b
outside -> r.b
`)
	base, err := runLocalSeeds(t.Context(), input, []int64{1}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := perpendicularScopeTrial(t.Context(), input, base); ok || err != nil {
		t.Fatalf("straight chain connections should keep their orientation: %v", err)
	}
	for _, e := range base.graph.Edges {
		if *e.From.D2ID == "outside" {
			detourScopeTestEdge(e)
		}
	}
	trial, ok, err := perpendicularScopeTrial(t.Context(), input, base)
	if err != nil || !ok {
		t.Fatalf("no perpendicular trial: %v", err)
	}
	wanted := map[string]geo.Orientation{"p": geo.Bottom, "q": geo.Left, "r": geo.NONE}
	for _, n := range trial.graph.Nodes {
		if dir, check := wanted[*n.D2ID]; check && trial.graph.Direction(n) != dir {
			t.Fatalf("%s: direction %v, want %v", *n.D2ID, trial.graph.Direction(n), dir)
		}
	}
	restoreScopeHints(input, trial.graph)
	if equal, err := sameDirectionMetadata(t.Context(), input.graph, trial.graph); err != nil || !equal {
		t.Fatalf("authored directions did not survive the trial: %v", err)
	}
}

func TestRankedScopesKeepTreeAndParallelRouting(t *testing.T) {
	// These contain multiple bends but no independent lanes rejoining.
	for _, source := range []string{
		"a -> b; a -> b; c",
		"a -> b; a -> c; d -> b; e -> b",
		"a -> b; a -> c; d -> e; f -> e",
	} {
		_, input := directionTestInput(t, source)
		base := seedResult{graph: &layoutgraph.Graph{Edges: []*layoutgraph.Edge{{Points: make([]*geo.Point, 4)}}}}
		if _, ok, err := rankedScopeTrial(t.Context(), input, base); err != nil || ok {
			t.Fatalf("%q produced a trial: %v, %v", source, ok, err)
		}
	}
}

// Retain the actual endpoints and send the middle of the route outside
// their bounding box so the fixture exercises a placement worth retrying.
func detourScopeTestEdge(e *layoutgraph.Edge) {
	a, b := e.Points[0], e.Points[len(e.Points)-1]
	if a.X == b.X {
		x := a.X + 2*layoutgraph.ConnectedNodeGap
		e.Points = []*geo.Point{a, geo.NewPoint(x, a.Y), geo.NewPoint(x, b.Y), b}
	} else {
		y := max(a.Y, b.Y) + 2*layoutgraph.ConnectedNodeGap
		e.Points = []*geo.Point{a, geo.NewPoint(a.X, y), geo.NewPoint(b.X, y), b}
	}
}

func TestRankableArrivals(t *testing.T) {
	var a, b, c, d layoutgraph.Node
	forward := &layoutgraph.Edge{ID: 1, From: &a, To: &c, SourceArrowhead: layoutgraph.NoArrowhead, TargetArrowhead: layoutgraph.TriangleArrowhead}
	reverse := &layoutgraph.Edge{ID: 2, From: &c, To: &b, SourceArrowhead: layoutgraph.TriangleArrowhead, TargetArrowhead: layoutgraph.NoArrowhead}
	bent := &layoutgraph.Edge{ID: 3, From: &d, To: &c, SourceArrowhead: layoutgraph.NoArrowhead, TargetArrowhead: layoutgraph.TriangleArrowhead}
	g := &layoutgraph.Graph{Edges: []*layoutgraph.Edge{forward, reverse, bent}}
	forward.Points = []*geo.Point{geo.NewPoint(-30, 10), geo.NewPoint(0, 10)}
	reverse.Points = []*geo.Point{geo.NewPoint(0, 20), geo.NewPoint(-30, 20)}
	bent.Points = []*geo.Point{geo.NewPoint(-30, 40), geo.NewPoint(-30, 30), geo.NewPoint(0, 30)}
	small := rankableArrivals(g, true)
	if small[forward.ID] || small[reverse.ID] || !small[bent.ID] {
		t.Fatalf("small graph should retry a bent approach; got %v", small)
	}
	if large := rankableArrivals(g, false); len(large) != 0 {
		t.Fatalf("independent tips in a large graph qualified: %v", large)
	}
	// The direction decides which route end carries the arrowhead.
	reverse.Points = []*geo.Point{geo.NewPoint(0, 10), geo.NewPoint(-45, 10)}
	large := rankableArrivals(g, false)
	if !large[forward.ID] || !large[reverse.ID] || large[bent.ID] {
		t.Fatalf("unexpected rankable arrivals: %v", large)
	}

}

func TestRankTrialNeedsCrowdedMergeInSelectedScope(t *testing.T) {
	g := layoutgraph.NewGraph()
	a := clearanceNode(g, 0, 0, 100, 100)
	b := clearanceNode(g, 200, 0, 100, 100)
	target := clearanceNode(g, 100, 200, 100, 100)
	first := g.Connect(a, target)
	second := g.Connect(b, target)
	first.SourceArrowhead, first.TargetArrowhead = layoutgraph.NoArrowhead, layoutgraph.TriangleArrowhead
	second.SourceArrowhead, second.TargetArrowhead = layoutgraph.NoArrowhead, layoutgraph.TriangleArrowhead
	first.Points = []*geo.Point{geo.NewPoint(50, 100), geo.NewPoint(120, 200)}
	second.Points = []*geo.Point{geo.NewPoint(250, 100), geo.NewPoint(180, 200)}
	// Extra wires elsewhere make a whole-graph relayout expensive. One of
	// them crosses the converging inputs; both still have separate tips.
	for len(g.Edges) < 9 {
		e := g.Connect(a, b)
		e.SourceArrowhead, e.TargetArrowhead = layoutgraph.NoArrowhead, layoutgraph.NoArrowhead
		e.Points = []*geo.Point{geo.NewPoint(0, 175), geo.NewPoint(400, 175)}
	}
	first.ID, second.ID = 1, 2
	if len(rankableArrivals(g, false)) != 0 {
		t.Fatal("unrelated crossings cannot justify reranking distinct inputs")
	}
	second.Points[1] = first.Points[1].Copy()
	worth := rankableArrivals(g, false)
	if !worth[first.ID] || !worth[second.ID] {
		t.Fatal("distinct branches reach one painted tip")
	}
	second.From = a
	if len(rankableArrivals(g, false)) != 0 {
		t.Fatal("two coincident connections from the same source are not a meeting of branches")
	}

}

func TestPerpendicularScopesKeepOversizeChainVertical(t *testing.T) {
	_, input := directionTestInput(t, `direction: down
	stage: {a -> b -> c -> d}
	before -> stage.a`)
	base, err := runLocalSeeds(t.Context(), input, []int64{1}, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range base.graph.Edges {
		if e.From.Container == nil {
			detourScopeTestEdge(e)
			break
		}
	}
	// The nodes were measured once, before placement. A narrow vertical
	// drawing cannot accommodate these boxes side by side even at zero gap.
	for _, n := range input.graph.Nodes {
		if n.Container != nil {
			n.Width = 1200
		}
	}
	_, ok, err := perpendicularScopeTrial(t.Context(), input, base)
	if err != nil || ok {
		t.Fatalf("unfit horizontal chain triggered a placement: %v", err)
	}
}
