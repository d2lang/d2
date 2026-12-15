package d2talalayout

import (
	"context"
	"sync/atomic"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
)

// A later trial may only need hints from the finished drawing, not its
// geometry. Try computing it while the ordinary drawing finishes, then
// rebuild the hints at the normal decision point. Only an exact match can
// supply a result. Comparisons always use the finished incumbent.
type trialPreview struct {
	anchors   anchorPlan
	completed *anchorResults

	input     seedInput
	reorder   bool
	seed      int64
	placement seedResult
}

func (p *trialPreview) plan(ctx context.Context, source *d2graph.Graph, input seedInput, seeds []int64, concurrency int, best seedResult) {
	if !seedsRunConcurrently || concurrency < 3 || layoutgraph.HasTransactionWorkGuard(ctx) {
		return
	}
	// Planning runs on a partially finished drawing. Like the ordinary
	// optional refinements, a failed preview leaves the incumbent alone.
	defer func() {
		if recover() != nil {
			*p = trialPreview{}
		}
	}()
	g := best.graph
	if withinAnchorLimit(g) {
		if concurrency >= 4 && len(seeds) == 3 && likelyStableAnchors(best) {
			p.anchors, _ = planInterfaceAnchors(ctx, seeds, best.seed, best)
		}
		return
	}
	// Beyond the interface trial size limit a second full placement
	// can dominate finishing. Only start a single independent seed.
	if !canTryAlternative(ctx, source, g) {
		return
	}
	for _, t := range placementTrials() {
		trial, ok, err := t.build(ctx, input, best)
		if err != nil {
			return
		}
		if !ok {
			continue
		}
		starts := t.starts(trial, seeds, best.seed)
		if len(starts) != 1 {
			return
		}
		p.input, p.reorder, p.seed = trial, t.reorder, starts[0]
		return
	}
}

// likelyStableAnchors predicts whether the boundary sides chosen from
// the first placement will survive finishing. It only schedules work.
// planInterfaceAnchors still decides whether a trial is needed, and run
// requires the eventual hints and seed order to match exactly.
func likelyStableAnchors(best seedResult) bool {
	g, m := best.graph, best.metrics
	// Small and sparse drawings finish too quickly to amortize a miss.
	// Crossings inside a group can substantially rearrange its terminals.
	if len(g.Edges) < 16 || 2*len(g.Edges) <= len(g.Nodes) || m.InteriorCrossings != m.CrossContainerCrossings {
		return false
	}
	if len(g.Edges) >= 20 && m.InteriorCrossings >= 2 {
		return true
	}

	// On smaller drawings, prefer direct routes. With no crossings a
	// hidden terminal is itself a reason to revisit the wall, even when
	// spacing or a detour still needs attention.
	if m.TextOcclusions != 0 {
		return false
	}
	switch m.InteriorCrossings {
	case 0:
		if m.HiddenTerminals == 0 && (m.Detour != 0 || best.has(seedFixedGapTargets)) {
			return false
		}
	case 1:
		return false
	default:
		if m.Detour != 0 {
			return false
		}
	}
	// Label-heavy inputs can change their preferred sides during clearance.
	labels := 0
	for _, e := range g.Edges {
		if e.Label != nil {
			labels++
		}
	}
	return labels*2 < len(g.Edges)
}

// A preview and the ordinary search can lend each other finished workers.
// Keep this separate from anchorSpareKey. Only anchor searches can start
// a gap replay before seed selection or change the order of stretch jobs.
type previewSpareKey struct{}

func (p *trialPreview) run(ctx context.Context, source *d2graph.Graph, input seedInput, concurrency int, final *anchorPlan, finish func(context.Context, int) error) error {
	n := len(p.anchors.seeds)
	if p.input.graph != nil {
		n = 1
	}
	if n == 0 {
		return finish(ctx, concurrency)
	}
	// Keep discovery private. A discarded placement must not enable
	// a two-way flow trial on the ordinary drawing.
	other, cancel := context.WithCancel(hierarchy.WithTwoWayFlows(ctx, new(atomic.Bool)))
	defer cancel()
	var err error
	var spare atomic.Int32
	runParallelTasks(2, func(i int) {
		if i == 0 {
			ordinary := context.WithValue(ctx, trialWorkersKey{}, concurrency-n)
			err = finish(context.WithValue(ordinary, previewSpareKey{}, &spare), concurrency-n)
			if err != nil || p.input.graph == nil && !p.anchors.equal(*final) {
				cancel()
			} else {
				// The ordinary result is complete. Anchor trials that are
				// still finishing can now use its share of the workers.
				spare.Add(int32(concurrency - n))
			}
		} else if p.input.graph != nil {
			defer spare.Add(1)
			serial := context.WithValue(other, trialWorkersKey{}, 1)
			p.placement, _ = refineSeedResult(serial, seedResult{}, func() (seedResult, error) {
				return runLocalSeeds(serial, p.input, []int64{p.seed}, 1)
			})
		} else {
			p.completed = p.anchors.parallel(other, source, input, &spare)
		}
	})
	if p.completed != nil && !p.anchors.equal(*final) {
		p.completed = nil
	}
	return err
}

// The three builders clone the same immutable graph and change only the
// order of siblings, scope directions or which scopes are ranked. The
// depth-first node order identifies every sibling order.
func (p *trialPreview) matches(trial seedInput, reorder bool, starts []int64) bool {
	if p.placement.graph == nil || p.reorder != reorder || len(starts) != 1 || p.seed != starts[0] {
		return false
	}
	a, b := p.input.graph, trial.graph
	if a.IsRootHierarchy != b.IsRootHierarchy || a.IsRootOrthogonal != b.IsRootOrthogonal || len(a.Nodes) != len(b.Nodes) || len(a.Directions) != len(b.Directions) || a.Directions[nil] != b.Directions[nil] {
		return false
	}
	for i, n := range a.Nodes {
		m := b.Nodes[i]
		ad, okA := a.Directions[n]
		bd, okB := b.Directions[m]
		if m.ID != n.ID || m.ForceHierarchy != n.ForceHierarchy || m.ForceOrthogonal != n.ForceOrthogonal || ad != bd || okA != okB {
			return false
		}
	}
	return true
}
