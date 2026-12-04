package hierarchy

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
)

func twoWay(edge *layoutgraph.Edge) {
	edge.SourceArrowhead = layoutgraph.TriangleArrowhead
	edge.TargetArrowhead = layoutgraph.TriangleArrowhead
}

// main <-> a beside main -> x: both ends of the two-way link carry arrows of
// their own. isSource rejects main for it, and a for the same reason, so the
// flow has no source. Ordinary discovery leaves it to free placement and
// reports it; the trial's discovery ranks it.
func TestTwoWayFlowIsRankedOnlyForTheTrial(t *testing.T) {
	const main, a, x, y, z = 0, 1, 2, 3, 4
	g, nodes := newDirectedGraph(5, [][2]int{{main, a}, {main, x}, {a, y}, {x, y}, {x, z}})
	twoWay(g.Edges[0])

	var found atomic.Bool
	h, err := new(Discovery).build(WithTwoWayFlows(t.Context(), &found), g, false, Candidates(g), nil)
	if err != nil {
		t.Fatal(err)
	}
	if h != nil || !found.Load() {
		t.Fatalf("ordinary discovery ranked the flow: %v, reported it: %v; want false, true", h != nil, found.Load())
	}
	h, err = new(Discovery).build(WithTwoWayFlows(t.Context(), nil), g, false, Candidates(g), nil)
	if err != nil {
		t.Fatal(err)
	}
	if h == nil {
		t.Fatal("the trial did not rank a flow whose first step has a two-way link")
	}
	if level := h.Levels()[nodes[main]]; level != 0 || h.LevelCount != 3 {
		t.Fatalf("main is on level %d of %d, want 0 of 3", level, h.LevelCount)
	}
}

// A two-way link to a store with no arrows of its own still keeps main from
// being a source, so this component is neither reported nor ranked.
func TestTwoWayLinkToAStoreStillRejectsTheSource(t *testing.T) {
	const main, store, x, y, z = 0, 1, 2, 3, 4
	g, _ := newDirectedGraph(5, [][2]int{{main, store}, {main, x}, {x, y}, {x, z}})
	twoWay(g.Edges[0])

	var found atomic.Bool
	for _, ctx := range []context.Context{t.Context(), WithTwoWayFlows(t.Context(), &found), WithTwoWayFlows(t.Context(), nil)} {
		h, err := new(Discovery).build(ctx, g, false, Candidates(g), nil)
		if err != nil {
			t.Fatal(err)
		}
		if h != nil {
			t.Fatalf("a flow that starts at a shape with a two-way link to a store was ranked on %d levels", h.LevelCount)
		}
	}
	if found.Load() {
		t.Fatal("a flow that starts at a shape with a two-way link to a store was reported for the trial")
	}
}
