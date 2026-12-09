package d2talalayout

import (
	"slices"
	"testing"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/lib/geo"
)

func TestFrameOrderKeepsBankItemsInSourceOrder(t *testing.T) {
	_, input := directionTestInput(t, `
panel: {
  hub: {bus}
  small: {one; two}
  medium: {one; two; three}
  large: {one; two; three; four}
  hub.bus -> small.one
  hub.bus -> medium.one
  hub.bus -> large.one
}
`)
	trial, ok, err := frameOrderTrial(t.Context(), input, seedResult{})
	if err != nil || !ok {
		t.Fatalf("frame order trial did not run: %v", err)
	}
	ids := func(nodes []*layoutgraph.Node) []string {
		var ids []string
		for _, n := range nodes {
			ids = append(ids, *n.D2ID)
		}
		return ids
	}
	panel := trial.graph.Nodes[0]
	if got := ids(trial.graph.Containers[panel]); !slices.Equal(got, []string{"panel.large", "panel.medium", "panel.small", "panel.hub"}) {
		t.Fatalf("bank order %v", got)
	}
	large := trial.graph.Containers[panel][0]
	if got := ids(trial.graph.Containers[large]); !slices.Equal(got, []string{"panel.large.one", "panel.large.two", "panel.large.three", "panel.large.four"}) {
		t.Fatalf("item order %v", got)
	}
	if !slices.Equal(ids(input.graph.Containers[input.graph.Nodes[0]]), []string{"panel.hub", "panel.small", "panel.medium", "panel.large"}) {
		t.Fatal("candidate reordered the original input")
	}
	if _, ok, err := frameOrderTrial(t.Context(), trial, seedResult{}); err != nil || ok {
		t.Fatalf("sorted banks produced another order: attempted=%v, error=%v", ok, err)
	}
	restoreFrameOrder(input.graph, trial.graph)
	if !slices.Equal(ids(trial.graph.Nodes), ids(input.graph.Nodes)) {
		t.Fatal("routed records no longer match their original slots")
	}
}

func TestExternalFrameOrderUsesOutsideNeighbors(t *testing.T) {
	_, input := directionTestInput(t, `
sources: {alpha; beta; gamma}
targets: {one; two; three}
sources.alpha -> targets.three
sources.beta -> targets.two
sources.gamma -> targets.one
`)
	base, err := runLocalSeeds(t.Context(), input, []int64{1}, 1)
	if err != nil {
		t.Fatal(err)
	}
	first, second := base.graph.Edges[0], base.graph.Edges[1]
	first.Points = []*geo.Point{geo.NewPoint(0, 50), geo.NewPoint(100, 50)}
	second.Points = []*geo.Point{geo.NewPoint(0, 85), geo.NewPoint(100, 85)}
	third := base.graph.Edges[2]
	third.Points = []*geo.Point{geo.NewPoint(50, 75), geo.NewPoint(50, 100)}
	if _, ok, err := frameOrderTrial(t.Context(), input, base); err != nil || ok {
		t.Fatalf("one crossing in a bundle: attempted=%v, err=%v", ok, err)
	}
	third.Points = []*geo.Point{geo.NewPoint(50, 0), geo.NewPoint(50, 100)}
	trial, ok, err := frameOrderTrial(t.Context(), input, base)
	if err != nil || !ok {
		t.Fatalf("frame order trial did not run: %v", err)
	}
	var sourceOrder, targetOrder []*layoutgraph.Node
	for _, n := range trial.graph.Nodes {
		switch *n.D2ID {
		case "sources":
			sourceOrder = trial.graph.Containers[n]
		case "targets":
			targetOrder = trial.graph.Containers[n]
		}
	}
	if *sourceOrder[0].D2ID != "sources.gamma" || *targetOrder[0].D2ID != "targets.one" {
		t.Fatalf("expected peers sharing neighbors to correspond, got %s and %s", *sourceOrder[0].D2ID, *targetOrder[0].D2ID)
	}
}

func TestFrameOrderCrossingEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		want         bool
	}{
		{"direct connections of sibling frames", "a:{x}; b:{y}; c:{z}; d:{w}; a -> b; c -> d", true},
		{"unrelated bundles", "a:{x}; b:{y}; c:{z}; d:{w}; e:{u}; f:{v}; g:{s}; h:{t}; a.x -> b.y; c.z -> d.w; e.u -> f.v; g.s -> h.t", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, input := directionTestInput(t, tc.source)
			edges := input.graph.Edges
			for i := 0; i < len(edges); i += 2 {
				offset := float64(i * 100)
				edges[i].Points = []*geo.Point{geo.NewPoint(offset, 30), geo.NewPoint(offset+60, 30)}
				edges[i+1].Points = []*geo.Point{geo.NewPoint(offset+30, 0), geo.NewPoint(offset+30, 60)}
			}
			got, err := quality.FrameOrderCongestion(t.Context(), input.graph)
			if err != nil || got != tc.want {
				t.Fatalf("congested=%v, want %v, err=%v", got, tc.want, err)
			}
		})
	}
}

func TestBankFanRequiresIndependentBanks(t *testing.T) {
	_, input := directionTestInput(t, `hub:{x}; a:{one}; b:{two}; c:{three}
hub.x -> a.one
hub.x -> b.two
hub.x -> c.three
a.one -> b.two`)
	if bankFan(input.graph, nil) {
		t.Fatal("a direct link between satellites makes their order a routing decision")
	}
}
