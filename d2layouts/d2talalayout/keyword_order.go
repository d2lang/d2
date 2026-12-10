package d2talalayout

import (
	"context"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
)

type keywordProbesKey struct{}

// probeKeywordOrders has the seed attempts run in ctx record whether a scope
// the author ranked with shape: hierarchy would be ordered differently with
// both sweeps. Only the attempts Layout selects from are probed, so the
// second drawing is paid once per layout at most.
func probeKeywordOrders(ctx context.Context) context.Context {
	return context.WithValue(ctx, keywordProbesKey{}, true)
}

func probesKeywordOrders(ctx context.Context) bool {
	return ctx.Value(keywordProbesKey{}) != nil
}

// finishKeywordOrders finishes the selected seed as placed, and again with
// every keyworded scope ordered by both sweeps, sifting and untangling
// (hierarchy.WithKeywordOrder), then keeps the drawing the completed-layout
// score prefers. The selected attempt found a keyworded scope where that order
// counts fewer crossings between ranks; everywhere else the two orders are the
// same, so only such diagrams pay for the second drawing.
//
// The drawings are compared finished. The passes after the seeds can turn out
// differently for the two orders: narrower ranks, for one, may keep their
// routes apart in one order and not in the other. It returns the ranks of the
// bound scopes of the drawing it keeps.
func finishKeywordOrders(ctx context.Context, graph *d2graph.Graph, input seedInput, selected *seedResult) (*hierarchy.Ranks, error) {
	seed := selected.seed
	ordered := hierarchy.WithKeywordOrder(ctx)
	attempt := runLocalSeed(ordered, input, 0, seed)
	ranks, err := finishPasses(ctx, graph, input, selected)
	if err != nil {
		return nil, err
	}
	if attempt.err != nil {
		return ranks, ctx.Err()
	}
	candidate := attempt.result
	candidate.seed = seed
	candidateRanks, err := finishPasses(ordered, graph, input, &candidate)
	if err != nil {
		// Like other optional strategies, a trial that fails leaves the
		// selected drawing in place.
		return ranks, ctx.Err()
	}
	if candidate.score.compare(selected.score) < 0 {
		*selected = candidate
		ranks = candidateRanks
	}
	return ranks, nil
}
