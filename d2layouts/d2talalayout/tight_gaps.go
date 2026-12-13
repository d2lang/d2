package d2talalayout

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
)

// A replay either consumes the checkpoint on demand or returns an already
// computed trial. Selection still runs on the caller in the usual order.
type gapReplay func(context.Context) (*layoutgraph.Graph, bool, error)

type anchorGapReplay struct {
	spare   *atomic.Int32
	work    sync.WaitGroup
	started bool
}

// start borrows at most one unused anchor worker. The checkpoint owns an
// independent clone, and ctx excludes the ordinary run's probes and work
// guard. The seed joins this worker even on an error or panic. A pipeline
// retry discards the old replay and uses its own checkpoint.
func (a *anchorGapReplay) start(ctx context.Context, cp *engine.PreGapCheckpoint) gapReplay {
	if cp == nil {
		return nil
	}
	if !seedsRunConcurrently || a == nil || a.started {
		return cp.Resume
	}
	spare := a.spare
	for n := spare.Load(); n > 0; n = spare.Load() {
		if !spare.CompareAndSwap(n, n-1) {
			continue
		}
		a.started = true
		var g *layoutgraph.Graph
		var same bool
		var err error
		a.work.Go(func() {
			defer spare.Add(1)
			defer recoverAsError("tight gaps", &err)
			g, same, err = cp.Resume(engine.WrapFastContext(placement.WithTightGaps(ctx)))
		})
		return func(context.Context) (*layoutgraph.Graph, bool, error) { return g, same, err }
	}
	return cp.Resume
}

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
	replay := incumbent.resumeGaps
	incumbent.resumeGaps = nil
	// The ordinary run recorded every point at which this option could affect
	// placement. A repeat using only the same fixed targets has the same score,
	// which cannot replace the incumbent under the strict comparison below.
	if incumbent.fixedGapTargets && !layoutgraph.HasTransactionWorkGuard(ctx) {
		return ctx, incumbent, ctx.Err()
	}
	tight := engine.WrapFastContext(placement.WithTightGaps(ctx))
	var attempt localSeedAttempt
	if replay != nil && !layoutgraph.HasTransactionWorkGuard(ctx) {
		var identical bool
		attempt, identical = resumeTightGapSeed(tight, ctx, input, incumbent, replay)
		if err := ctx.Err(); err != nil {
			return ctx, incumbent, err
		}
		if identical {
			return ctx, incumbent, nil
		}
	} else {
		attempt = runLocalSeed(tight, input, 0, incumbent.seed)
		if err := ctx.Err(); err != nil {
			return ctx, incumbent, err
		}
	}
	if attempt.err != nil || attempt.result.score.compare(incumbent.score) >= 0 {
		return ctx, incumbent, nil
	}
	attempt.result.seed = incumbent.seed
	return tight, attempt.result, nil
}

func resumeTightGapSeed(
	tightCtx context.Context,
	evalCtx context.Context,
	input seedInput,
	incumbent seedResult,
	replay gapReplay,
) (attempt localSeedAttempt, identical bool) {
	attempt.seed = incumbent.seed
	defer func() {
		if recover() != nil {
			attempt.result = seedResult{}
			attempt.err = context.Canceled
			if evalCtx.Err() == nil {
				attempt.err = engineErrInternalInvariant
			}
			identical = false
		}
	}()
	laidOut, same, err := replay(tightCtx)
	if err != nil {
		attempt.err = err
		return attempt, false
	}
	if same {
		return attempt, true
	}
	attempt.result, attempt.err = evaluateSeedResult(evalCtx, input, laidOut)
	attempt.result.horizontalSource = incumbent.horizontalSource
	attempt.result.directionEligible = incumbent.directionEligible
	attempt.result.staggeredHerd = incumbent.staggeredHerd
	attempt.result.fixedGapTargets = false
	attempt.result.keywordOrderDiffers = incumbent.keywordOrderDiffers
	return attempt, false
}

var engineErrInternalInvariant = errInternalInvariant{}

type errInternalInvariant struct{}

func (errInternalInvariant) Error() string {
	return "TALA seed layout failed due to an internal invariant"
}
