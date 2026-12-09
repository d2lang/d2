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
	for _, n := range trial.graph.Nodes {
		if n.ForceHierarchy != (*n.D2ID == "stage2") {
			t.Fatalf("unexpected hierarchy flag for %s", *n.D2ID)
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

func TestStraightIndependentArrivals(t *testing.T) {
	var a, b, c, d layoutgraph.Node
	forward := &layoutgraph.Edge{ID: 1, From: &a, To: &c, SourceArrowhead: layoutgraph.NoArrowhead, TargetArrowhead: layoutgraph.TriangleArrowhead}
	reverse := &layoutgraph.Edge{ID: 2, From: &c, To: &b, SourceArrowhead: layoutgraph.TriangleArrowhead, TargetArrowhead: layoutgraph.NoArrowhead}
	bent := &layoutgraph.Edge{ID: 3, From: &d, To: &c, SourceArrowhead: layoutgraph.NoArrowhead, TargetArrowhead: layoutgraph.TriangleArrowhead}
	g := &layoutgraph.Graph{Edges: []*layoutgraph.Edge{forward, reverse, bent}}
	forward.Points = []*geo.Point{geo.NewPoint(-30, 10), geo.NewPoint(0, 10)}
	reverse.Points = []*geo.Point{geo.NewPoint(0, 20), geo.NewPoint(-30, 20)}
	bent.Points = []*geo.Point{geo.NewPoint(-30, 40), geo.NewPoint(-30, 30), geo.NewPoint(0, 30)}
	clear := straightIndependentArrivals(g)
	if !clear[forward.ID] || !clear[reverse.ID] || clear[bent.ID] {
		t.Fatalf("expected both straight arrivals to be independent: %v", clear)
	}
	// For a reverse arrow the painted tip is at the first route point.
	reverse.Points = []*geo.Point{geo.NewPoint(0, 10), geo.NewPoint(-45, 10)}
	if shared := straightIndependentArrivals(g); shared[forward.ID] || shared[reverse.ID] {
		t.Fatalf("coincident forward and reverse tips remained independent: %v", shared)
	}
}
