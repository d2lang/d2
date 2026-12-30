package d2talalayout

import (
	"context"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestJunctionScore(t *testing.T) {
	g, _, err := d2compiler.Compile("", strings.NewReader("a -- b\nc -- d\n(a -- b)[0] -- (c -- d)[0]"), nil)
	if err != nil {
		t.Fatal(err)
	}
	for i, o := range g.Objects {
		o.Box = geo.NewBox(geo.NewPoint(float64(i%2)*220-20, float64(i/2)*120-10), 20, 20)
	}
	top, bottom, branch := g.Edges[0], g.Edges[1], g.Edges[2]
	top.Route = []*geo.Point{{X: 0, Y: 0}, {X: 200, Y: 0}}
	bottom.Route = []*geo.Point{{X: 0, Y: 120}, {X: 200, Y: 120}}
	branch.Route = []*geo.Point{{X: 100, Y: 0}, {X: 100, Y: 120}}
	branch.SrcEdgePosition, branch.DstEdgePosition = .5, .5
	score := func() junctionScore {
		t.Helper()
		s, err := scoreJunctions(t.Context(), g)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	clean := score()
	if clean.shared != 0 || clean.collisions != 0 || clean.crossings != 0 || clean.crowded != 0 || clean.bends != 0 || clean.branches < 110 {
		t.Fatalf("two intentional junctions: %+v", clean)
	}
	g.Edges[0], g.Edges[2] = branch, top
	if s := score(); s != clean || s.betterThan(clean) {
		t.Fatalf("forward reference changed score: %+v vs %+v", s, clean)
	}
	// The end of a branch can lie in the interior of both axes of a
	// diagonal host's bounding box without crossing that host.
	top.Route[0].Y, top.Route[1].Y = -40, 40
	if s := score(); s.crossings != 0 {
		t.Fatalf("diagonal contact counted as crossing: %+v", s)
	}
	top.Route[0].Y, top.Route[1].Y = 0, 0
	straight := branch.Route
	branch.Route = []*geo.Point{straight[0], {X: 150, Y: 0}, {X: 150, Y: 80}, {X: 100, Y: 80}, straight[1]}
	if s := score(); s.shared <= 0 {
		t.Fatalf("missed branch following its host: %+v", s)
	}
	branch.Route = []*geo.Point{straight[0], {X: 100, Y: 40}, {X: 150, Y: 40}, {X: 150, Y: 80}, {X: 100, Y: 80}, straight[1]}
	detour := score()
	if detour.bends != 4 || detour.branches < clean.branches+70 || !clean.betterThan(detour) {
		t.Fatalf("failed to prefer short route: %+v vs %+v", clean, detour)
	}
	// Crossing the host again, away from the intended junction, still counts.
	branch.Route = []*geo.Point{straight[0], {X: 100, Y: 40}, {X: 150, Y: 40}, {X: 150, Y: -40}, {X: 50, Y: -40}, {X: 50, Y: 80}, {X: 100, Y: 80}, straight[1]}
	if s := score(); s.crossings != 2 {
		t.Fatalf("expected two crossings with own host: %+v", s)
	}
	branch.Route = straight
	top.Label.Value = "caption"
	top.LabelDimensions = d2target.TextDimensions{Width: 40, Height: 16}
	top.LabelPosition = new(label.InsideMiddleCenter.String())
	if s := score(); s.crowded == 0 || s.betterThan(detour) {
		t.Fatalf("label over junction: %+v", s)
	}
	top.Label.Value = ""
	g.Objects[1].TopLeft = geo.NewPoint(90, 50)
	if s := score(); s.collisions == 0 || s.betterThan(detour) {
		t.Fatalf("branch hidden by unrelated shape: %+v", s)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := scoreJunctions(ctx, g); err != context.Canceled {
		t.Fatalf("expected cancellation, got %v", err)
	}
}

func TestJunctionScoreTradeoffs(t *testing.T) {
	base := junctionScore{wire: 400, branches: 140, area: 40000}
	for _, s := range []junctionScore{
		{crossings: 1},
		{crowded: 1},
		{collisions: 1},
		{wire: 380, branches: 140, area: 40000, bends: 2},
		{wire: 390, branches: 160, area: 40000},
		{wire: 400, branches: 140, area: 50000},
	} {
		if s.betterThan(base) {
			t.Errorf("accepted %+v over %+v", s, base)
		}
	}
}

// Two taps trade routes. Looking only at the number of backtracking
// branches would accept a new detour on a previously straight line.
func TestGridTurnKeepsEachTap(t *testing.T) {
	host := &d2graph.Edge{}
	straight := geo.Route{{}, {X: 100}}
	loop := geo.Route{{}, {Y: 70}, {X: 100, Y: 70}, {X: 100}}
	a := &d2graph.Edge{SrcEdge: host, Route: straight}
	b := &d2graph.Edge{DstEdge: host, Route: loop}
	s := saveJunctionBoard(&d2graph.Graph{Edges: []*d2graph.Edge{a, b}})
	b.Route = straight
	if !s.keepsGridTaps() {
		t.Fatal("rejected a straight tap")
	}
	a.Route = loop
	if s.keepsGridTaps() {
		t.Fatal("transferred a detour between branches")
	}
	a.Route = geo.Route{{}, {Y: 40}, {X: 100, Y: 40}}
	if s.keepsGridTaps() {
		t.Fatal("made one branch both longer and more winding")
	}
}
