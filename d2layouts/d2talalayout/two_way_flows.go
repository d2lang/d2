package d2talalayout

import (
	"context"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
)

// considerTwoWayFlows runs when discovery left to free placement a flow that
// two-way or undirected links kept from having a source or a sink. It lays the
// seeds out once more with such flows ranked, finishes the best of them the way
// the selected drawing was finished, and compares the two finished drawings.
//
// Neither is better in advance: ranking can turn a stacked column into rows, and
// it can bend connections that free placement drew straight. The ranked drawing
// must add none of the defects that quality.Inspect counts. It then wins with a
// better completed-layout score, or when it removes a crossing without growing
// the area or the wire: the rows that replace a crossed column cost bends, which
// the score counts as well. Like other optional strategies, a trial that fails
// leaves the selected drawing in place. Like any refinement, the ranked drawing
// may not draw more of the connections that ranks holds the incumbent to
// backward (breaksRanks). It returns the drawing it keeps with the connections
// that drawing's bound scopes rank: ranks for the incumbent, and for a ranked
// drawing whose own bound placement brought none, as one whose placement
// failed, which keeps the rule for the passes after it.
func considerTwoWayFlows(ctx context.Context, graph *d2graph.Graph, input seedInput, seeds []int64, concurrency int, incumbent seedResult, ranks *hierarchy.Ranks) (selected seedResult, selectedRanks *hierarchy.Ranks) {
	defer func() {
		if recover() != nil {
			selected, selectedRanks = incumbent, ranks
		}
	}()
	ranked := hierarchy.WithTwoWayFlows(ctx, nil)
	candidate, err := runLocalSeeds(ranked, input, seeds, concurrency)
	var candidateRanks *hierarchy.Ranks
	if err == nil {
		candidateRanks, err = finishLayout(ranked, graph, input, &candidate)
	}
	if err != nil || breaksRanks(hierarchy.WithRanks(ctx, ranks), incumbent.graph, candidate.graph) {
		return incumbent, ranks
	}
	if candidateRanks == nil {
		candidateRanks = ranks
	}
	before, err := quality.Inspect(ctx, incumbent.graph)
	if err != nil {
		return incumbent, ranks
	}
	after, err := quality.Inspect(ctx, candidate.graph)
	if err != nil || after.NodeOverlaps > before.NodeOverlaps || after.RouteObstructions > before.RouteObstructions ||
		after.TextOcclusions > before.TextOcclusions || after.HiddenTerminals > before.HiddenTerminals || after.Crossings > before.Crossings {
		return incumbent, ranks
	}
	oldScore, err := quality.Evaluate(ctx, incumbent.graph)
	if err != nil {
		return incumbent, ranks
	}
	newScore, err := quality.Evaluate(ctx, candidate.graph)
	if err == nil && (newScore.Compare(oldScore) < 0 ||
		after.Crossings < before.Crossings && newScore.Area <= oldScore.Area && after.RouteLength <= before.RouteLength) {
		return candidate, candidateRanks
	}
	return incumbent, ranks
}
