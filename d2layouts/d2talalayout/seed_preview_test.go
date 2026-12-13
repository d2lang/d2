package d2talalayout

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func TestSeedPreview(t *testing.T) {
	g := layoutgraph.NewGraph()
	at := func(x, y float64) *layoutgraph.Node {
		n := layoutgraph.NewNode(layoutgraph.EntityID(len(g.Nodes)+1), 20, 20)
		n.TopLeft = geo.NewPoint(x, y)
		g.AddNewNodeToContainer(nil, n)
		return n
	}
	a, b, c, d := at(0, 0), at(100, 100), at(0, 100), at(100, 0)
	g.Connect(a, b)
	g.Connect(c, d)
	g.Connect(a, d)
	g.Connect(b, d).IsInvisible = true
	g.Connect(a, a)
	got, err := previewSeed(t.Context(), g)
	want := seedPreview{crossings: 1, offAxis: 2, diagonal: 2, wire: 400}
	if err != nil || got != want {
		t.Fatalf("preview %+v, %v, want %+v", got, err, want)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := previewSeed(ctx, g); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
}

func TestSeedPreviewRequiresAgreement(t *testing.T) {
	p := seedPreview{crossings: 18, offAxis: 28, diagonal: 10, wire: 600}
	ref := [2]seedPreview{{crossings: 12, offAxis: 24, diagonal: 9, wire: 500}, {crossings: 20, offAxis: 27, diagonal: 6, wire: 650}}
	results := [2]routedSeed{{true, 9, 18}, {true, 12, 28}}
	if !p.trails(ref) || !p.losesToRouted(results) {
		t.Fatal("missed clear lead")
	}
	for name, change := range map[string]func(*seedPreview){
		"few crossings":         func(r *seedPreview) { r.crossings = 13 },
		"no signal":             func(r *seedPreview) { r.crossings = 0 },
		"shorter wire":          func(r *seedPreview) { r.wire = 570 },
		"shorter inside groups": func(r *seedPreview) { r.internalWire = 40 },
		"matching alignment":    func(r *seedPreview) { r.offAxis = p.offAxis },
		"matching diagonals":    func(r *seedPreview) { r.diagonal = p.diagonal },
	} {
		x := ref
		change(&x[0])
		if p.trails(x) {
			t.Errorf("pruned with %s", name)
		}
	}
	ref[1].diagonal = p.diagonal
	if p.trails(ref) {
		t.Fatal("one good bend estimate was ignored")
	}
	for _, r := range []routedSeed{{}, {true, 18, 20}, {true, 9, 30}} {
		if p.losesToRouted([2]routedSeed{results[0], r}) {
			t.Errorf("pruned despite uncertain result %+v", r)
		}
	}
}

func TestSeedScreenEligibility(t *testing.T) {
	g := layoutgraph.NewGraph()
	a, b := layoutgraph.NewNode(1, 10, 10), layoutgraph.NewNode(2, 10, 10)
	g.AddNewNodeToContainer(nil, a)
	g.AddNewNodeToContainer(nil, b)
	for i := 1; i <= 201; i++ {
		g.Connect(a, b)
		if got := newSeedScreen(t.Context(), g, 3) != nil; got != (i >= 40 && i <= 200) {
			t.Fatalf("%d edges: screen enabled = %v", i, got)
		}
	}
}

func TestSeedPreviewWorkerOrder(t *testing.T) {
	const source = `a -> b -> c -> d -> a
e -> f -> g -> h -> e
a -> e
b -> f
c -> g
d -> h
a -> g
b -> h
c -> e
d -> f`
	ctx := t.Context()
	_, input, _ := selectedSeed(t, ctx, strings.Repeat(source+"\n", 3))
	seeds := []int64{2, 1, 3, 5}
	for _, workers := range []int{1, 2, 4} {
		for _, fail := range []bool{false, true} {
			screen := newSeedScreen(ctx, input.graph, len(seeds))
			if screen == nil {
				t.Fatal("missing preview")
			}
			best, err := coordinateLocalSeeds(ctx, seeds, workers, func(i int, seed int64) localSeedAttempt {
				seedCtx := ctx
				if fail && i == 1 {
					var cancel context.CancelFunc
					seedCtx, cancel = context.WithCancel(ctx)
					cancel()
				}
				return screen.run(seedCtx, input, i, seed)
			})
			if err != nil {
				t.Fatal(err)
			}
			valid := seeds
			if fail {
				valid = []int64{2, 3, 5}
			}
			full, err := runLocalSeeds(ctx, input, valid, 1)
			if err != nil || best.seed != full.seed || best.score != full.score {
				t.Fatalf("workers %d, failed reference %t: selected %d, exhaustive %d (%v)", workers, fail, best.seed, full.seed, err)
			}
		}
	}
}

// Five pairwise-crossing diagonals and six short, unrelated wires give
// ten projected crossings in a graph of eleven visible edges.
func TestSeedScreenStopsBeforeRouting(t *testing.T) {
	g := layoutgraph.NewGraph()
	at := func(x, y float64) *layoutgraph.Node {
		n := layoutgraph.NewNode(layoutgraph.EntityID(len(g.Nodes)+1), 10, 10)
		n.TopLeft = geo.NewPoint(x, y)
		g.AddNewNodeToContainer(nil, n)
		return n
	}
	for i := range 5 {
		y := 40 * float64(i)
		g.Connect(at(0, y), at(200, 165-y))
	}
	for i := range 6 {
		y := 300 + 40*float64(i)
		g.Connect(at(0, y), at(40, y))
	}
	s := &seedScreen{}
	for i := range s.placements {
		s.placements[i] = seedPreview{crossings: 2, diagonal: 2, offAxis: 2, wire: 500}
		s.routed[i] = routedSeed{clean: true, crossings: 1, penalty: 5}
	}
	if err := s.check(t.Context(), g); !errors.Is(err, errUnpromisingSeed) {
		t.Fatalf("expected early exit, got %v", err)
	}
	s.routed[0].clean = false
	if err := s.check(t.Context(), g); err != nil {
		t.Fatalf("expected full layout after reference failure: %v", err)
	}
}
