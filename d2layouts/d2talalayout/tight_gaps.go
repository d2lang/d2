package d2talalayout

import (
	"context"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
)

// considerTightGaps lays the selected seed out a second time with gap
// normalization free to stop short of its fixed target, and keeps that drawing
// when the completed-layout score prefers it. The fixed target leaves 150
// between any two connected nodes that start further apart than that; the
// minimum for such a pair is 60.
//
// The choice is made once per drawing. When the tighter drawing wins, the
// returned context carries the option into every later placement, so the
// passes that follow weigh their candidates against a like-for-like incumbent.
func considerTightGaps(ctx context.Context, input seedInput, incumbent seedResult) (context.Context, seedResult, error) {
	// The ordinary run recorded every point at which this option could affect
	// placement. A repeat using only the same fixed targets has the same score,
	// which cannot replace the incumbent under the strict comparison below.
	if incumbent.fixedGapTargets && !layoutgraph.HasTransactionWorkGuard(ctx) {
		return ctx, incumbent, ctx.Err()
	}
	tight := placement.WithTightGaps(ctx)
	attempt := runLocalSeed(tight, input, 0, incumbent.seed)
	if err := ctx.Err(); err != nil {
		return ctx, incumbent, err
	}
	if attempt.err != nil || attempt.result.score.compare(incumbent.score) >= 0 {
		return ctx, incumbent, nil
	}
	attempt.result.seed = incumbent.seed
	return tight, attempt.result, nil
}
