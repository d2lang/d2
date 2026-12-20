package d2talalayout

import (
	"context"
	"sync/atomic"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
)

// A full bar search can run alongside ordinary finishing. Record only the
// graph and the comparison inputs. Scoring happens after the two paths join.
type barPreview struct {
	candidates []barCandidate
}

type barCandidate struct {
	graph   *layoutgraph.Graph
	seed    int64
	ordered bool
}

func (p *barPreview) add(_ context.Context, r seedResult, seed int64, ordered bool) {
	p.candidates = append(p.candidates, barCandidate{r.graph, seed, ordered})
}

func (p *barPreview) visit(ctx context.Context, accept acceptBar) {
	ordered := hierarchy.WithKeywordOrder(ctx)
	for _, r := range p.candidates {
		c := ctx
		if r.ordered {
			c = ordered
		}
		accept(c, seedResult{graph: r.graph}, r.seed, r.ordered)
	}
}

func previewBarCaps(ctx context.Context, input seedInput, seeds []int64, workers int, best *seedResult, reserve seedSketch) map[layoutgraph.EntityID]placement.AxisPrescale {
	// Leave room for the two orders to run with two workers each. Predict
	// the full search only with twice the minimum crossing count, since
	// ordinary finishing often uncrosses a nearly clean layout.
	if !seedsRunConcurrently || workers < 5 || len(seeds) != 3 || !best.has(seedHasMetrics) ||
		best.metrics.InteriorCrossings < 2*fullBarCrossings || best.has(seedCenteredBranches) ||
		len(best.graph.Nodes) > 120 || len(best.graph.Edges) > 180 ||
		reserve.staggered || layoutgraph.HasTransactionWorkGuard(ctx) {
		return nil
	}
	return placement.KeywordFlowAxisCaps(input.graph)
}

func finishWithBars(ctx, trimCtx context.Context, source *d2graph.Graph, input seedInput, seeds []int64, workers int, best *seedResult, reserve seedSketch) (*localSeedAttempt, *barPreview, error) {
	caps := previewBarCaps(ctx, input, seeds, workers, best, reserve)
	if len(caps) == 0 {
		replay, err := finishWithReserve(trimCtx, source, input, best, reserve, workers)
		return replay, nil, err
	}

	// Only the incumbent gets the resize preview and the two-way discovery
	// flag. The bar search reads the immutable input, never the live result.
	other, cancel := context.WithCancel(hierarchy.WithTwoWayFlows(ctx, new(atomic.Bool)))
	defer cancel()
	var err, trialErr error
	preview := &barPreview{candidates: make([]barCandidate, 0, 4*len(seeds))}
	runParallelTasks(2, func(i int) {
		if i == 0 {
			err = finishLayout(context.WithValue(trimCtx, trialWorkersKey{}, 1), source, input, best)
			if err != nil || best.has(seedHasMetrics) && best.metrics.InteriorCrossings < fullBarCrossings {
				cancel()
			}
			return
		}
		defer recoverAsError("bar preview", &trialErr)
		trial := placement.WithPrescaleCaps(routing.WithKeywordFacePorts(other), caps)
		trial = context.WithValue(trial, trialWorkersKey{}, workers-1)
		plan := planBarTrials(seeds, seeds[0], fullBarCrossings, false, false)
		trialErr = plan.run(trial, source, input, workers-1, supportsRouteRefinements(source), preview.add)
	})
	if trialErr != nil || other.Err() != nil {
		preview = nil
	}
	return nil, preview, err
}
