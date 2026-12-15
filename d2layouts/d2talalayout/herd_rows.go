package d2talalayout

import (
	"context"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
)

// considerHerdRows lays the selected seed out a second time with every
// member of a herd (children of one container that connect into the same
// sibling container) offered the free places at the ends of the row its
// fellow members form, and keeps that drawing when the completed-layout score
// prefers it. Placement looks for such a member's place around the middle of
// the row, so one of several equal members can be left a row behind. After
// each alignment pass the trial also closes the gaps alignment leaves in
// lined-up rows (placement.CloseHerdRowHoles). The trial runs only when the
// selected placement left a member there.
//
// When the lined-up drawing wins, the returned context carries the option
// into every later placement, as the tight-gap trial does.
func considerHerdRows(ctx context.Context, input seedInput, incumbent seedResult) (context.Context, seedResult, error) {
	if !incumbent.has(seedStaggeredHerd) {
		return ctx, incumbent, nil
	}
	lined := placement.WithHerdRows(ctx)
	// There are only two ways to change the drawing: lining up a
	// member during placement or closing a hole after alignment. If
	// the original had no holes, an unchanged placement cannot win.
	trial := lined
	if incumbent.has(seedNoHerdHoles) && !layoutgraph.HasTransactionWorkGuard(ctx) {
		trial = placement.RequireHerdMove(lined)
	}
	attempt := runLocalSeed(trial, input, 0, incumbent.seed)
	if err := ctx.Err(); err != nil {
		return ctx, incumbent, err
	}
	if attempt.err != nil || attempt.result.score.compare(incumbent.score) >= 0 {
		return ctx, incumbent, nil
	}
	ok, err := structuralTrialImproves(ctx, incumbent, attempt.result)
	if err != nil {
		return ctx, incumbent, err
	}
	if !ok {
		return ctx, incumbent, nil
	}
	attempt.result.seed = incumbent.seed
	return lined, attempt.result, nil
}
