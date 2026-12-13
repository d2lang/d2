package d2talalayout

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
	"github.com/d2lang/d2/lib/geo"
)

func TestTrialPreviewAlternateInput(t *testing.T) {
	_, input := directionTestInput(t, "A.a -> B.a\nA.b -> B.b")
	clone, err := layoutgraph.Clone(t.Context(), input.graph)
	if err != nil {
		t.Fatal(err)
	}
	p := trialPreview{seed: 3, input: input, placement: seedResult{graph: input.graph}}
	trial := seedInput{graph: clone, bindings: input.bindings}
	match := func() bool { return p.matches(trial, false, []int64{3}) }
	if !match() {
		t.Fatal("independent clone should match")
	}
	if p.matches(trial, true, []int64{3}) || p.matches(trial, false, []int64{1}) || p.matches(trial, false, []int64{3, 1}) {
		t.Fatal("accepted a different placement or seed set")
	}
	clone.IsRootHierarchy = true
	if match() {
		t.Fatal("accepted a changed root rank")
	}
	clone.IsRootHierarchy = false
	n := clone.Nodes[0]
	n.ForceHierarchy = true
	if match() {
		t.Fatal("accepted a changed scope rank")
	}
	n.ForceHierarchy = false
	clone.Directions[n] = geo.Right
	if match() {
		t.Fatal("accepted a changed direction")
	}
	delete(clone.Directions, n)
	clone.Nodes[0], clone.Nodes[1] = clone.Nodes[1], clone.Nodes[0]
	if match() {
		t.Fatal("accepted a changed discovery order")
	}
}

func TestTrialPreviewAnchors(t *testing.T) {
	ctx := context.WithValue(t.Context(), trialWorkersKey{}, 4)
	seeds := []int64{1, 2, 3}
	src, input, best := selectedSeed(t, ctx, `App.a -- App.b -- App.c -- App.d -- App.e -- App.f -- App.g -- App.h -- App.i -- App.j
Store.a -- Store.b -- Store.c -- Store.d -- Store.e -- Store.f -- Store.g -- Store.h -- Store.i -- Store.j
App.j -- Store.a
App.a -- Store.j`)
	// Set the scheduling signal explicitly so improving the first placement
	// cannot silently disable the test.
	best.flags |= seedHasMetrics
	best.metrics.InteriorCrossings = 2
	best.metrics.CrossContainerCrossings = 2

	guarded, _, err := layoutgraph.EnsureTransactionWorkGuard(ctx, "test")
	if err != nil {
		t.Fatal(err)
	}
	var disabled trialPreview
	disabled.plan(guarded, src, input, seeds, 4, best)
	disabled.plan(ctx, src, input, seeds, 3, best)
	if len(disabled.anchors.seeds) > 0 {
		t.Fatal("started with a shared guard or too few workers")
	}
	var p trialPreview
	p.plan(ctx, src, input, seeds, 4, best)
	if !seedsRunConcurrently {
		if len(p.anchors.seeds) > 0 {
			t.Fatal("started a trial without a scheduler")
		}
		return
	}
	if len(p.anchors.seeds) != 3 {
		t.Fatal("expected three early trials")
	}
	confirmed, err := planInterfaceAnchors(ctx, seeds, best.seed, best)
	if err != nil || !p.anchors.equal(confirmed) {
		t.Fatalf("repeated hints should match: %v", err)
	}
	synctest.Test(t, func(t *testing.T) {
		err = p.run(ctx, src, input, 4, &confirmed, func(inner context.Context, n int) error {
			// Let the three anchor trials finish before the ordinary batch.
			synctest.Wait()
			spare, _ := inner.Value(previewSpareKey{}).(*atomic.Int32)
			if n != 1 || spare == nil || spare.Load() != 3 || inner.Value(anchorSpareKey{}) != nil {
				return fmt.Errorf("expected one ordinary worker and three idle preview workers")
			}
			var calls [4]int
			if !runTrialGroups(inner, len(calls), func(c context.Context, i int) {
				if c.Value(trialWorkersKey{}) != 1 || spare.Load() != 0 {
					t.Error("incorrect worker reservation for a nested group")
				}
				calls[i]++
			}) || calls != [4]int{1, 1, 1, 1} || spare.Load() != 3 {
				return fmt.Errorf("ordinary batch calls %v, idle workers %d", calls, spare.Load())
			}
			return nil
		})
	})
	if err != nil || p.completed == nil {
		t.Fatalf("missing matching trials: %v", err)
	}
	for i, out := range p.completed {
		if out.err != nil || out.cand.graph == nil || out.cand.seed != confirmed.seeds[i] {
			t.Fatalf("trial %d seed %d, expected %d, error %v", i, out.cand.seed, confirmed.seeds[i], out.err)
		}
	}
	confirmed.seeds[0], confirmed.seeds[1] = confirmed.seeds[1], confirmed.seeds[0]
	if p.anchors.equal(confirmed) {
		t.Fatal("accepted a different comparison order")
	}
	confirmed.seeds[0], confirmed.seeds[1] = confirmed.seeds[1], confirmed.seeds[0]
	confirmed.hints = placement.InterfaceHints{99: {100: layoutgraph.WallRight}}
	err = p.run(ctx, src, input, 4, &confirmed, func(inner context.Context, n int) error {
		if n != 1 || inner.Value(trialWorkersKey{}) != 1 {
			t.Error("did not reserve exactly three workers")
		}
		return nil
	})
	if err != nil || p.completed != nil {
		t.Fatalf("mismatched hints must discard early results: %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	err = p.run(cancelled, src, input, 4, &confirmed, func(inner context.Context, n int) error {
		cancel()
		return inner.Err()
	})
	if !errors.Is(err, context.Canceled) || p.completed != nil {
		t.Fatalf("unexpected cancellation result: %v", err)
	}
}

func TestTrialPreviewFrameOrder(t *testing.T) {
	if !seedsRunConcurrently {
		t.Skip("requires the scheduler")
	}
	ctx := context.WithValue(t.Context(), trialWorkersKey{}, 3)
	code := `sources: {alpha; beta; gamma}
targets: {one; two; three}
sources.alpha -> targets.three
sources.beta -> targets.two
sources.gamma -> targets.one
`
	// Grow past the anchor trial limit without adding any more links.
	for i := 0; i < 54; i++ {
		code += fmt.Sprintf("extra%d\n", i)
	}
	src, input := directionTestInput(t, code)
	best, err := runLocalSeeds(ctx, input, []int64{1}, 1)
	if err != nil {
		t.Fatal(err)
	}
	best.graph.Edges[0].Points = []*geo.Point{geo.NewPoint(0, 50), geo.NewPoint(100, 50)}
	best.graph.Edges[1].Points = []*geo.Point{geo.NewPoint(0, 85), geo.NewPoint(100, 85)}
	best.graph.Edges[2].Points = []*geo.Point{geo.NewPoint(50, 0), geo.NewPoint(50, 100)}
	var p trialPreview
	seeds := []int64{2, 1, 3}
	p.plan(ctx, src, input, seeds, 3, best)
	if p.input.graph == nil || !p.reorder || p.seed != 2 {
		t.Fatal("missing frame order preview")
	}
	err = p.run(ctx, src, input, 3, &anchorPlan{}, func(inner context.Context, n int) error {
		if n != 2 || inner.Value(trialWorkersKey{}) != 2 {
			t.Error("expected two remaining workers")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	trial, ok, err := frameOrderTrial(ctx, input, best)
	if err != nil || !ok || !p.matches(trial, true, seeds[:1]) {
		t.Fatalf("rebuilt frame order did not match: %v", err)
	}
}

func TestLikelyStableAnchors(t *testing.T) {
	g := layoutgraph.NewGraph()
	for i := 0; i < 20; i++ {
		n := layoutgraph.NewNode(layoutgraph.EntityID(i+1), 50, 50)
		g.AddNodeUnchecked(n)
		if i > 0 {
			g.Connect(g.Nodes[i-1], n)
		}
	}
	best := seedResult{graph: g}
	check := func(name string, want bool) {
		t.Helper()
		if got := likelyStableAnchors(best); got != want {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}
	check("no pending changes", true)
	best.flags |= seedFixedGapTargets
	check("pending gaps", false)
	best.metrics.HiddenTerminals = 1
	best.metrics.Detour = 2
	check("hidden terminal", true)
	best.metrics.TextOcclusions = 1
	check("obstructed text", false)
	best.metrics.TextOcclusions = 0
	best.metrics.InteriorCrossings = 2
	check("crossings within a group", false)
	best.metrics.CrossContainerCrossings = 2
	check("detour on a small graph", false)
	best.metrics.Detour = 0
	check("two direct crossings", true)
	best.metrics.CrossContainerCrossings = 1
	best.metrics.InteriorCrossings = 1
	check("single crossing", false)
	best.metrics.CrossContainerCrossings = 0
	best.metrics.InteriorCrossings = 0
	for _, e := range g.Edges[:10] {
		e.Label = &layoutgraph.Label{}
	}
	check("label-heavy", false)
	best.metrics.InteriorCrossings = 2
	best.metrics.CrossContainerCrossings = 2
	g.Connect(g.Nodes[0], g.Nodes[19])
	check("existing large crossing case", true)
}
