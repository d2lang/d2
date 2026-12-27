package d2talalayout

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
)

func TestBarTrialPlan(t *testing.T) {
	seeds := []int64{7, 8, 9}
	for _, c := range []struct {
		crossings          int64
		hub, orderDiffers  bool
		nseeds, finish     int
		eligible, required bool
	}{
		{0, true, false, 1, 1, true, false},
		{1, false, true, 1, 0, false, false},
		{1, true, false, 3, 2, true, false},
		{2, false, true, 1, 1, true, true},
		{3, false, true, 3, 2, true, true},
		{7, false, false, 3, 2, true, false},
		{8, false, false, 3, 3, true, true},
		{18, true, true, 3, 3, true, true},
	} {
		p := planBarTrials(seeds, 9, c.crossings, c.hub, c.orderDiffers)
		want := seeds
		if c.nseeds == 1 {
			want = []int64{9}
		}
		if !slices.Equal(p.seeds, want) || p.maxFinish != c.finish || p.eligible != c.eligible || p.required != c.required {
			t.Errorf("for %+v got %+v", c, p)
		}
	}
}

// The complete bipartite graph retains enough crossings after finishing
// to use both orders. Compare every visit, even repeated candidates.
func TestBarPreview(t *testing.T) {
	if !seedsRunConcurrently {
		t.Skip("requires parallel trials")
	}
	ctx := hierarchy.WithTwoWayFlows(context.WithValue(t.Context(), trialWorkersKey{}, 5), new(atomic.Bool))
	var s strings.Builder
	s.WriteString("layout: hierarchical\n")
	for a := range 5 {
		for b := range 5 {
			fmt.Fprintf(&s, "a%d -> b%d\n", a, b)
		}
	}
	g, input, initial := selectedSeed(t, ctx, s.String())
	seeds := DefaultOptions().Seeds
	winner := initial.seed
	if len(previewBarCaps(ctx, input, seeds, 4, &initial, seedSketch{})) != 0 || len(previewBarCaps(ctx, input, seeds, 5, &initial, seedSketch{staggered: true})) != 0 {
		t.Fatal("reserved workers were used for a preview")
	}
	sparse := initial
	sparse.metrics.InteriorCrossings = 2*fullBarCrossings - 1
	if len(previewBarCaps(ctx, input, seeds, 5, &sparse, seedSketch{})) != 0 {
		t.Fatal("started a preview too close to the cutoff")
	}
	_, early, err := finishWithBars(ctx, ctx, g, input, seeds, 5, &initial, seedSketch{})
	if err != nil {
		t.Fatal(err)
	}
	if early == nil || len(early.candidates) == 0 {
		t.Fatalf("missing bar preview with %d crossings", initial.metrics.InteriorCrossings)
	}
	trial := placement.WithPrescaleCaps(routing.WithKeywordFacePorts(ctx), placement.KeywordFlowAxisCaps(input.graph))
	plan := planBarTrials(seeds, winner, initial.metrics.InteriorCrossings, false, false)
	var ordinary, replay barPreview
	if err := plan.run(trial, g, input, 5, supportsRouteRefinements(g), ordinary.add); err != nil {
		t.Fatal(err)
	}
	early.visit(trial, replay.add)
	if len(ordinary.candidates) != len(replay.candidates) {
		t.Fatalf("got %d visits, want %d", len(replay.candidates), len(ordinary.candidates))
	}
	for i, a := range ordinary.candidates {
		b := replay.candidates[i]
		if a.seed != b.seed || a.ordered != b.ordered || len(a.graph.Nodes) != len(b.graph.Nodes) || len(a.graph.Edges) != len(b.graph.Edges) {
			t.Fatalf("different candidate at visit %d", i)
		}
		for j, n := range a.graph.Nodes {
			m := b.graph.Nodes[j]
			if n.ID != m.ID || n.Width != m.Width || n.Height != m.Height || !reflect.DeepEqual(n.TopLeft, m.TopLeft) {
				t.Fatalf("visit %d moved node %d", i, j)
			}
		}
		for j, e := range a.graph.Edges {
			f := b.graph.Edges[j]
			if e.ID != f.ID || !reflect.DeepEqual(e.Points, f.Points) {
				t.Fatalf("visit %d changed edge %d", i, j)
			}
		}
	}
}
