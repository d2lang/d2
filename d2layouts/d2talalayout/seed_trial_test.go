package d2talalayout

import (
	"context"
	"errors"
	"testing"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/lib/geo"
)

func TestSeedSketchAndContainment(t *testing.T) {
	g := crossedLaneGraph()
	g.Edges[1].IsInvisible = true
	e := g.Connect(g.Edges[0].From, g.Edges[1].From)
	e.Points = geo.Route{geo.NewPoint(140, 100), geo.NewPoint(170, 100), geo.NewPoint(170, 580), geo.NewPoint(140, 580)}
	s := sketchSeed(seedResult{graph: g, flags: seedStaggeredHerd}, -7)
	if s.internalBends != 2 || s.externalBends != 4 || !s.staggered || s.seed != -7 {
		t.Fatalf("unexpected seed summary %+v", s)
	}
	if !containedSeedRoutes(g) {
		t.Fatal("rejected wire inside its own frame")
	}
	e.Points[1].X, e.Points[2].X = 210, 210
	if containedSeedRoutes(g) {
		t.Fatal("accepted wire leaving its own frame")
	}
}

func TestReserveSeed(t *testing.T) {
	best := seedSketch{seed: 5, internalBends: 8, externalBends: 10, crossings: 5, hidden: 2}
	a := seedSketch{seed: 9, internalBends: 5, externalBends: 19, crossings: 6, staggered: true}
	b := a
	b.seed, b.internalBends, b.score.penalty = 0, 4, 20
	c := b
	c.seed, c.crossings, c.hidden = -4, 0, 1
	if got := reserveSeed(best, []seedSketch{b, a}); got != b {
		t.Fatalf("missed cleaner interiors behind a higher raw penalty: %+v", got)
	}
	if got := reserveSeed(best, []seedSketch{c, b, a}); got != c {
		t.Fatalf("missed crossing-free option with fewer hidden terminals: %+v", got)
	}
	tied := a
	tied.seed = 2
	if got := reserveSeed(best, []seedSketch{a, tied}); got != tied {
		t.Fatal("did not respect configured tie break")
	}
	for name, mutate := range map[string]func(*seedSketch){
		"incumbent":          func(s *seedSketch) { s.seed = best.seed },
		"no row alternative": func(s *seedSketch) { s.staggered = false },
		"no interior saving": func(s *seedSketch) { s.internalBends = best.internalBends },
		"no external detour": func(s *seedSketch) { s.externalBends = best.externalBends + best.internalBends },
		"hard defect":        func(s *seedSketch) { s.score.hardDefects++ },
		"label hit":          func(s *seedSketch) { s.labels++ },
		"hidden tips":        func(s *seedSketch) { s.crossings, s.hidden = 0, best.hidden },
	} {
		bad := a
		mutate(&bad)
		if reserveSeed(best, []seedSketch{bad}).staggered {
			t.Errorf("reserved %s", name)
		}
	}
	best.crossings = 0
	if reserveSeed(best, []seedSketch{a, c}).staggered {
		t.Fatal("reconsidered crossing-free incumbent")
	}
}

func TestBetterSeedDrawing(t *testing.T) {
	b := alternativeMeasure{width: 100, height: 100, area: 10000, wire: 1000, bends: 10,
		Metrics: quality.Metrics{InteriorCrossings: 6}}
	b.Crossings = 7
	m := b
	m.width, m.area, m.bends, m.InteriorCrossings, m.Crossings = 120, 12000, 7, 2, 3
	if !betterSeedDrawing(m, b) {
		t.Fatal("expected a substantial crossing reduction to justify a wider drawing")
	}
	for name, mutate := range map[string]func(*alternativeMeasure){
		"too wide":                func(x *alternativeMeasure) { x.width = 126 },
		"too few crossings saved": func(x *alternativeMeasure) { x.InteriorCrossings++ },
		"obstruction":             func(x *alternativeMeasure) { x.RouteObstructions++ },
		"coincident tips":         func(x *alternativeMeasure) { x.coincident++ },
		"hidden terminals":        func(x *alternativeMeasure) { x.HiddenTerminals++ },
		"longer wire":             func(x *alternativeMeasure) { x.wire++ },
		"escape":                  func(x *alternativeMeasure) { x.escapes++ },
	} {
		bad := m
		mutate(&bad)
		if betterSeedDrawing(bad, b) {
			t.Errorf("accepted %s", name)
		}
	}
}

func TestReservedSeedCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	g := crossedLaneGraph(350, 550)
	result, err := considerReservedSeed(ctx, &d2graph.Graph{}, seedInput{graph: g}, seedResult{graph: g}, seedSketch{staggered: true}, nil)
	if !errors.Is(err, context.Canceled) || result.graph != g {
		t.Fatalf("expected original graph and cancellation, got %p, %v", result.graph, err)
	}
}

func TestFinishWithReserve(t *testing.T) {
	const source = `a.x -> b.x -> c.x
a.y -> b.y -> c.y
a.x -> c.y
a.y -> c.x`
	var serial layoutScore
	for _, workers := range []int{1, 2} {
		ctx := placement.WithPlacementMemo(t.Context())
		src, input, best := selectedSeed(t, ctx, source)
		reserve := seedSketch{seed: -5, staggered: true, crossings: 3}
		replay, err := finishWithReserve(ctx, src, input, &best, reserve, workers)
		if err != nil {
			t.Fatal(err)
		}
		if workers == 1 {
			serial = best.score
		} else if best.score != serial {
			t.Fatalf("concurrent placement changed the incumbent: %+v vs %+v", best.score, serial)
		}
		if workers == 1 || !seedsRunConcurrently {
			if replay != nil {
				t.Fatal("serial execution should defer the reserve")
			}
			continue
		}
		if replay == nil || replay.err != nil || replay.result.graph == best.graph || replay.seed != reserve.seed {
			t.Fatal("missing or aliased reserve placement")
		}
		direct := runLocalSeed(placement.WithHerdRows(ctx), input, 0, reserve.seed)
		if direct.err != nil || replay.result.score != direct.result.score {
			t.Fatalf("parallel reserve differs from direct replay: %+v vs %+v (%v)", replay.result.score, direct.result.score, direct.err)
		}
	}
}
