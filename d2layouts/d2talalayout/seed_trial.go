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

// Keep just the evidence for a second placement. A losing seed can own a
// large graph and a checkpoint, neither of which should outlive selection.
type seedSketch struct {
	seed                         int64
	score                        layoutScore
	internalBends, externalBends int
	crossings, labels, hidden    int64
	staggered                    bool
}

func sketchSeed(r seedResult, seed int64) seedSketch {
	s := seedSketch{
		seed: seed, score: r.score, staggered: r.has(seedStaggeredHerd),
		crossings: r.metrics.InteriorCrossings, labels: r.metrics.TextOcclusions,
		hidden: r.metrics.HiddenTerminals,
	}
	for _, e := range r.graph.Edges {
		if e.IsInvisible || len(e.Points) < 3 {
			continue
		}
		if childInScope(e.From, nil) == childInScope(e.To, nil) {
			s.internalBends += len(e.Points) - 2
		} else {
			s.externalBends += len(e.Points) - 2
		}
	}
	return s
}

// Reconsider at most one staggered placement. Moving children into a row
// can fix the long routes between frames while keeping tidy interiors.
// Spend that replay only when the inter-frame routes alone have more
// bends than the entire incumbent. Smaller imbalances are common.
// A seed that already avoids all proper crossings and exposes more ports
// instead deserves its ordinary finishing passes.
func reserveSeed(best seedSketch, others []seedSketch) seedSketch {
	if best.crossings == 0 {
		return seedSketch{}
	}
	var selected seedSketch
	for _, s := range others {
		if !s.staggered || s.seed == best.seed || s.score.hardDefects > best.score.hardDefects || s.labels > best.labels {
			continue
		}
		if s.crossings == 0 {
			if s.hidden >= best.hidden {
				continue
			}
		} else if best.crossings < 4 || s.internalBends >= best.internalBends || s.externalBends <= best.internalBends+best.externalBends {
			continue
		}
		if !selected.staggered || s.preferOver(selected) {
			selected = s
		}
	}
	return selected
}

// Prefer a crossing-free start, then the cleanest interiors. On an exact
// tie use the later configured seed, as in the initial selection.
func (s seedSketch) preferOver(other seedSketch) bool {
	if (s.crossings == 0) != (other.crossings == 0) {
		return s.crossings == 0
	}
	if s.internalBends != other.internalBends {
		return s.internalBends < other.internalBends
	}
	return s.score.compare(other.score) <= 0
}

func seedTrialsAllowed(src *d2graph.Graph, g *layoutgraph.Graph) bool {
	if src == nil || src.Root == nil {
		return false
	}
	if len(g.Containers) < 3 || len(g.Edges) < 2 || len(g.Edges) > 200 || len(g.Nodes) > 200 ||
		g.IsTweenSample || g.HasFixedNode() || !canFinishSpacing(src) || src.Root.IsNonOrthogonalHierarchy() {
		return false
	}
	for _, n := range g.Nodes {
		if len(n.Nears) > 0 {
			return false
		}
	}
	for _, e := range g.Edges {
		if e.IsNestedProxy || e.MovingIcon.Footprint != 0 {
			return false
		}
	}
	return true
}

func runLayoutSeeds(ctx context.Context, src *d2graph.Graph, input seedInput, seeds []int64, concurrency int) (seedResult, seedSketch, error) {
	allowTrials := len(seeds) >= 2 && seedTrialsAllowed(src, input.graph) && !layoutgraph.HasTransactionWorkGuard(ctx)
	screen := newSeedScreen(ctx, input.graph, len(seeds))
	if !allowTrials && screen == nil {
		best, err := runLocalSeeds(ctx, input, seeds, concurrency)
		return best, seedSketch{}, err
	}
	// Each worker writes to its own slot. Scan in configured order only after
	// all attempts have returned, independent of worker completion order.
	var sketches []seedSketch
	if allowTrials {
		sketches = make([]seedSketch, len(seeds))
	}
	best, err := coordinateLocalSeeds(ctx, seeds, concurrency, func(i int, seed int64) localSeedAttempt {
		a := screen.run(ctx, input, i, seed)
		if allowTrials && a.err == nil && a.result.has(seedStaggeredHerd) {
			sketches[i] = sketchSeed(a.result, seed)
		}
		return a
	})
	if err != nil || !allowTrials || best.metrics.InteriorCrossings == 0 {
		return best, seedSketch{}, err
	}
	reserve := reserveSeed(sketchSeed(best, best.seed), sketches)
	// A crossing-free reserve runs the full set of passes. Keep it within
	// the same size limits as elastic stretch.
	if reserve.crossings == 0 && (len(input.graph.Nodes) > 120 || len(input.graph.Edges) > 180) {
		reserve = seedSketch{}
	}
	return best, reserve, nil
}

// All initial workers have joined. Reuse one slot to place the reserve
// while the winner finishes. Keep the serial path lazy: it can skip the
// replay altogether if finishing clears the last crossing.
func finishWithReserve(ctx context.Context, src *d2graph.Graph, input seedInput, best *seedResult, reserve seedSketch, concurrency int) (*localSeedAttempt, error) {
	if !seedsRunConcurrently || concurrency < 2 || !reserve.staggered {
		return nil, finishLayout(ctx, src, input, best)
	}
	var replay localSeedAttempt
	var err error
	runParallelTasks(2, func(i int) {
		if i == 0 {
			err = finishLayout(context.WithValue(ctx, trialWorkersKey{}, concurrency-1), src, input, best)
			return
		}
		// The replay shares the placement memo, but must not trigger
		// a two-way flow trial for the incumbent.
		var found atomic.Bool
		other := hierarchy.WithTwoWayFlows(ctx, &found)
		if reserve.crossings != 0 {
			other = placement.WithHerdRows(other)
		}
		replay = runLocalSeed(other, input, 0, reserve.seed)
	})
	return &replay, err
}

func considerReservedSeed(ctx context.Context, src *d2graph.Graph, input seedInput, best seedResult, reserve seedSketch, replay *localSeedAttempt) (seedResult, error) {
	if !reserve.staggered {
		return best, nil
	}
	return refineSeedResult(ctx, best, func() (seedResult, error) {
		// Several spacing passes retain the earlier diagnostic snapshot.
		baseline := best
		baseline.flags &^= seedHasMetrics
		b, err := measureAlternative(ctx, baseline)
		if err != nil || b.InteriorCrossings == 0 {
			return best, err
		}
		align := reserve.crossings != 0
		if align {
			ctx = placement.WithHerdRows(ctx)
		}
		if replay == nil {
			attempt := runLocalSeed(ctx, input, 0, reserve.seed)
			replay = &attempt
		}
		if replay.err != nil {
			return best, replay.err
		}
		trial := replay.result
		trial.seed = reserve.seed
		if align {
			// The row placement should already have saved bends or crossings.
			if trial.metrics.InteriorCrossings > b.InteriorCrossings || trial.metrics.InteriorCrossings == b.InteriorCrossings && countRouteBends(trial.graph) >= b.bends {
				return best, nil
			}
			trial, err = finishSelectedLayout(ctx, src, input, trial, supportsRouteRefinements(src))
		} else {
			err = finishPasses(ctx, src, input, &trial)
			if err == nil {
				if trial.has(seedElasticTightGaps) {
					ctx = placement.WithTightGaps(ctx)
				}
				if trial.has(seedElasticHerdRows) {
					ctx = placement.WithHerdRows(ctx)
				}
				trial, err = considerElasticStretch(ctx, src, input, trial)
			}
		}
		if err != nil {
			return best, err
		}
		trial, err = finishSpacing(ctx, input, trial, rankedScopes(input.graph))
		if err != nil {
			return best, err
		}
		trial, err = containFrameConnections(ctx, input, trial)
		if err != nil {
			return best, err
		}
		if align && supportsRefinementStyles(src) {
			if err := routing.SeparateSharedArrivals(ctx, trial.graph); err != nil {
				return best, err
			}
		}
		trial, err = evaluateSeedResult(ctx, input, trial.graph)
		if err != nil {
			return best, err
		}
		m, err := measureAlternative(ctx, trial)
		if err != nil || !betterSeedDrawing(m, b) {
			return best, err
		}
		if !containedSeedRoutes(trial.graph) {
			return best, nil
		}
		if ok, err := preservesRouteClearance(ctx, best.graph, trial.graph); err != nil || !ok {
			return best, err
		}
		trial.seed = reserve.seed
		return trial, nil
	})
}

// Fitting can decline to resize a rigid or connected frame. Do not
// promote a placement whose internal route or caption still escapes it.
func containedSeedRoutes(g *layoutgraph.Graph) bool {
	for _, e := range g.Edges {
		if e.IsInvisible || len(e.Points) < 2 {
			continue
		}
		if f := e.From.NearestSharedAncestor(e.To); f != nil {
			box := finishBox(f.TopLeft, f.Width, f.Height)
			if box.union(frameConnectionBounds(e)) != box {
				return false
			}
		}
	}
	return true
}

func betterSeedDrawing(m, b alternativeMeasure) bool {
	if m.NodeOverlaps > b.NodeOverlaps || m.RouteObstructions > b.RouteObstructions || m.TextOcclusions > b.TextOcclusions ||
		m.HiddenTerminals > b.HiddenTerminals || m.coincident > b.coincident || m.escapes > b.escapes ||
		m.InteriorCrossings > b.InteriorCrossings || m.InteriorCrossings == b.InteriorCrossings && m.Crossings > b.Crossings ||
		m.bends > b.bends || m.wire > b.wire {
		return false
	}
	// Keep the same corner margin to within a stroke on a new placement.
	for id, pair := range m.corners {
		old := b.corners[id]
		if pair[0] > old[0]+2 || pair[1] > old[1]+2 {
			return false
		}
	}
	// Give a substantially less tangled drawing room to spread in either
	// dimension. A small win or a tie must fit the current footprint.
	if m.width > 1.25*b.width || m.height > 1.25*b.height {
		return false
	}
	if m.InteriorCrossings+4 <= b.InteriorCrossings && m.Crossings < b.Crossings && m.bends < b.bends {
		return true
	}
	return m.area <= b.area && m.materialGain(b)
}
