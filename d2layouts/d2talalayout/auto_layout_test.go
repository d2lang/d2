package d2talalayout

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
)

const automaticCaptions = `A.a -> B.b: acknowledge delivery
A.b -> B.a: ok
B.a -> C.a: acknowledge delivery
B.b -> C.a: ok
B.a -> C.b: submit order
C.b -> D.b: ok
C.a -> D.a`

const automaticCrossings = `A.a -> E.a
A.b -> E.b
A.a -> E.b: acknowledge delivery
A.a -> D.a
B.b -> C.b
B.b -> D.a
B.b -> D.b
B.b -> E.b
C.a -> E.a
C.a -> D.a
D.a -> E.b: submit order
D.a -> E.a`

func TestAutomaticPlacement(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		mode         placementMode
	}{
		{"captions", automaticCaptions, rankGroups},
		{"crossings", automaticCrossings, rankRoot},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := placement.WithPlacementMemo(t.Context())
			g, input, initial := selectedSeed(t, ctx, tc.source)
			snapshot := snapshotD2Graph(t, g)
			plan := chooseAutomaticLayout(ctx, g, input, DefaultOptions().Seeds, initial)
			if plan.seed == 0 || plan.mode != tc.mode {
				t.Fatalf("missing placement trial: %+v", plan)
			}
			trial := plan.build(ctx, g, input)
			if trial.graph == nil || trial.graph == initial.graph || trial.graph.IsRootHierarchy || input.graph.IsRootHierarchy {
				t.Fatal("missing trial or leaked hierarchy hint")
			}
			for _, graph := range []*layoutgraph.Graph{input.graph, trial.graph} {
				for _, n := range graph.Nodes {
					if n.ForceHierarchy {
						t.Fatal("retained a temporary group hierarchy")
					}
				}
			}
			if tc.mode == rankGroups && trial.metrics.TextOcclusions >= initial.metrics.TextOcclusions ||
				tc.mode == rankRoot && trial.metrics.InteriorCrossings >= initial.metrics.InteriorCrossings {
				t.Fatal("trial did not repair the targeted defect")
			}
			snapshot.assertUnchanged(t, g)
			if err := applySeedResult(ctx, g, trial); err != nil {
				t.Fatal(err)
			}
			want := snapshotD2Graph(t, g)
			for _, workers := range []int{1, 3} {
				got, _, _ := selectedSeed(t, ctx, tc.source)
				if err := Layout(ctx, got, &Options{MaxConcurrency: workers}); err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(snapshotD2Graph(t, got).serialized, want.serialized) {
					t.Errorf("%d workers: expected the improved drawing", workers)
				}
			}
		})
	}
}

func TestAutomaticPlacementEligibility(t *testing.T) {
	ctx := t.Context()
	g, input, best := selectedSeed(t, ctx, automaticCaptions)
	seeds := DefaultOptions().Seeds
	check := func(ctx context.Context, name string, seeds []int64) {
		t.Helper()
		if p := chooseAutomaticLayout(ctx, g, input, seeds, best); p.seed != 0 {
			t.Errorf("unexpected retry for %s: %+v", name, p)
		}
	}
	check(ctx, "custom seeds", []int64{3, 2, 1})
	guarded, _, err := layoutgraph.EnsureTransactionWorkGuard(ctx, "test")
	if err != nil {
		t.Fatal(err)
	}
	check(guarded, "aggregate work guard", seeds)
	input.graph.IsRootHierarchy = true
	check(ctx, "ranked root", seeds)
	input.graph.IsRootHierarchy = false
	input.graph.Nodes[0].ForceHierarchy = true
	check(ctx, "ranked group", seeds)
	input.graph.Nodes[0].ForceHierarchy = false
	g.Data = map[string]any{"tala-seeds": seeds}
	check(ctx, "diagram seeds", seeds)
	g.Data = nil
	best.metrics = quality.Metrics{}
	check(ctx, "clean layout", seeds)
}

func TestAutomaticPlacementTradeoffs(t *testing.T) {
	base := alternativeMeasure{width: 1000, height: 800, wire: 2000, bends: 12,
		Metrics: quality.Metrics{InteriorCrossings: 8, Crossings: 9}}
	m := base
	m.InteriorCrossings, m.Crossings, m.bends, m.wire, m.height = 2, 3, 7, 1600, 1100
	if !autoImproves(m, base) {
		t.Fatal("rejected shorter, straighter routes that removed most crossings")
	}
	for name, mutate := range map[string]func(*alternativeMeasure){
		"small win on a larger board": func(x *alternativeMeasure) { x.InteriorCrossings, x.Crossings = 7, 8 },
		"stale area":                  func(x *alternativeMeasure) { x.height, x.area = 1400, 1 },
		"crowded port":                func(x *alternativeMeasure) { x.corners = map[layoutgraph.EntityID][2]float64{1: {0, 10}} },
		"label":                       func(x *alternativeMeasure) { x.TextOcclusions++ },
		"hidden terminal":             func(x *alternativeMeasure) { x.HiddenTerminals++ },
		"extra bends":                 func(x *alternativeMeasure) { x.bends = 18 },
		"long detour":                 func(x *alternativeMeasure) { x.wire = 3000 },
		"frame escape":                func(x *alternativeMeasure) { x.escapes++ },
		"obstruction":                 func(x *alternativeMeasure) { x.RouteObstructions++ },
	} {
		bad := m
		mutate(&bad)
		if autoImproves(bad, base) {
			t.Errorf("accepted %s", name)
		}
	}
}

func TestAutomaticPlacementCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	g, input, best := selectedSeed(t, ctx, automaticCaptions)
	plan := chooseAutomaticLayout(ctx, g, input, DefaultOptions().Seeds, best)
	cancel()
	if r := plan.build(ctx, g, input); r.graph != nil {
		t.Fatal("kept a canceled trial")
	}
	r, err := selectAutomaticLayout(ctx, g, input, best, seedResult{})
	if !errors.Is(err, context.Canceled) || r.graph != best.graph {
		t.Fatalf("lost cancellation or incumbent: %v", err)
	}
}

func TestAutomaticPlacementCrowding(t *testing.T) {
	ctx := t.Context()
	g, input, initial := selectedSeed(t, ctx, automaticCrossings)
	seeds := DefaultOptions().Seeds
	initial.metrics = quality.Metrics{InteriorCrossings: 4, CrossContainerCrossings: 4, HiddenTerminals: 1}
	for _, mode := range []placementMode{alignRows, reseed} {
		p := chooseAutomaticLayout(ctx, g, input, seeds, initial)
		if p.mode != mode || p.seed == 0 {
			t.Fatalf("got %+v, want placement mode %d", p, mode)
		}
		trial := p.build(ctx, g, input)
		if trial.graph == nil || trial.graph == initial.graph || trial.seed != p.seed {
			t.Fatal("trial should have its own drawing and seed")
		}
		initial.metrics.CrossContainerCrossings--
	}
}
