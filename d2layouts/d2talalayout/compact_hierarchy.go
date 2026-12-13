package d2talalayout

import (
	"context"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
)

// Along-flow and across-flow clearances serve different purposes. Reducing
// rank gaps may help a drawing that still needs its wider sibling corridors.
// Both trials start from the same input and seed. Compare in the original
// order even when their placements are built together.
func considerCompactHierarchy(ctx context.Context, input seedInput, incumbent seedResult, pending *seedResult, budget *hierarchyTrialBudget) (seedResult, error) {
	canTighten, siblings := compactableRanks(ctx, incumbent.graph)
	if !canTighten || !budget.take() {
		return incumbent, ctx.Err()
	}
	channels := siblings && len(incumbent.graph.Nodes) <= 128 && len(incumbent.graph.Edges) <= 256
	// With only one trial left, tighten both axes together.
	modes := []bool{channels && *budget == 0}
	if channels && *budget > 0 {
		modes = append(modes, true)
	}
	var candidates [2]seedResult
	var errs [2]error
	build := func(i int) {
		candidates[i], errs[i] = refineSeedResult(ctx, seedResult{}, func() (seedResult, error) {
			opts := engine.LayoutOptions{Seed: incumbent.seed, CompactHierarchySpacing: true, CompactHierarchyChannels: modes[i]}
			trialCtx := ctx
			if len(input.graph.Edges) <= 45 {
				trialCtx = routing.WithMultiFlavorHierarchy(ctx)
			}
			graph, err := engine.Layout(trialCtx, input.graph, opts)
			if err != nil {
				return seedResult{}, err
			}
			candidate, err := evaluateSeedResult(ctx, input, graph)
			if err != nil {
				return seedResult{}, err
			}

			candidate.seed = incumbent.seed
			candidate.hierarchyOptions = &opts
			return candidate, nil
		})
	}
	compare := func(incumbent, candidate seedResult) (seedResult, error) {
		return refineSeedResult(ctx, incumbent, func() (seedResult, error) {
			graph := candidate.graph
			if candidate.score.compare(incumbent.score) >= 0 || candidate.score.area >= incumbent.score.area {
				return incumbent, nil
			}
			before, err := quality.Inspect(ctx, incumbent.graph)
			if err != nil {
				return seedResult{}, err
			}
			after, err := quality.Inspect(ctx, graph)
			if err != nil {
				return seedResult{}, err
			}
			// Fewer bends can improve the aggregate score even when a new crossing or
			// obstruction appears. A spacing refinement must preserve these measures.
			if after.Crossings > before.Crossings || after.InteriorCrossings > before.InteriorCrossings ||
				after.RouteObstructions > before.RouteObstructions || after.NodeOverlaps > before.NodeOverlaps || after.TextOcclusions > before.TextOcclusions {
				return incumbent, nil
			}

			deferCandidate := after.HiddenTerminals > before.HiddenTerminals ||
				(after.HiddenTerminals > 0 && after.HiddenTerminals == before.HiddenTerminals && after.InteriorCrossings < before.InteriorCrossings)
			if !deferCandidate && after.HiddenTerminals == before.HiddenTerminals {
				separate, err := routing.PreservesSharedShafts(ctx, incumbent.graph, graph)
				if err != nil {
					return seedResult{}, err
				}
				deferCandidate = !separate
			}
			if deferCandidate {
				// Shared provisional arrowheads or shafts may separate during the normal
				// routing pass. Keep one already-built smaller placement with fewer
				// interior crossings for a comparison after both sets of routes are finished.
				if pending != nil && after.InteriorCrossings < before.InteriorCrossings &&
					(pending.graph == nil || candidate.score.compare(pending.score) < 0) {
					*pending = candidate
				}
				return incumbent, nil
			}
			return candidate, nil
		})
	}

	parallel := runParallelTrials(ctx, len(modes), nil, build)
	best := incumbent
	for i := range modes {
		if i > 0 && !budget.take() {
			break
		}
		if !parallel {
			build(i)
		}
		if errs[i] != nil {
			return best, errs[i]
		}
		if candidates[i].graph == nil {
			continue
		}
		var err error
		best, err = compare(best, candidates[i])
		if err != nil {
			return best, err
		}
	}
	return best, nil
}

// A deferred placement must actually eliminate a crossing once its arrowheads
// separate. Require the finished candidate to retain both readability and size.
func compareRepairedCompactLayout(ctx context.Context, graph *d2graph.Graph, input seedInput, incumbent, candidate seedResult) (seedResult, error) {
	return refineSeedResult(ctx, incumbent, func() (seedResult, error) {
		before, err := quality.Inspect(ctx, incumbent.graph)
		if err != nil || before.InteriorCrossings == 0 {
			return incumbent, err
		}
		candidate, err = finishSelectedLayout(ctx, graph, input, candidate, true)
		if err != nil {
			return incumbent, err
		}
		after, err := quality.Inspect(ctx, candidate.graph)
		if err != nil || after.InteriorCrossings >= before.InteriorCrossings || after.Crossings > before.Crossings ||
			after.HiddenTerminals != 0 || after.NodeOverlaps > before.NodeOverlaps || after.RouteObstructions > before.RouteObstructions ||
			after.TextOcclusions > before.TextOcclusions || after.RouteLength > before.RouteLength {
			return incumbent, err
		}
		separate, err := routing.PreservesSharedShafts(ctx, incumbent.graph, candidate.graph)
		if err != nil || !separate {
			return incumbent, err
		}
		oldScore, err := quality.Evaluate(ctx, incumbent.graph)
		if err != nil {
			return incumbent, err
		}
		newScore, err := quality.Evaluate(ctx, candidate.graph)
		if err != nil || newScore.Area > oldScore.Area || newScore.Compare(oldScore) >= 0 {
			return incumbent, err
		}
		candidate.score = layoutScore{
			hardDefects: after.NodeOverlaps + after.RouteObstructions,
			penalty:     newScore.Penalty,
			area:        newScore.Area,
		}
		return candidate, nil
	})
}

func compactableRanks(ctx context.Context, g *layoutgraph.Graph) (canTighten, siblings bool) {
	type rank struct {
		h     *layoutgraph.Hierarchy
		level int
	}
	// Once a second member is found on a level, its outer spacing can matter.
	// For singleton rows, reuse the level map to count boundary edges below.
	type boundary struct {
		edges   int
		labeled bool
	}
	ranks := make(map[rank]boundary)
	for _, node := range g.Nodes {
		if ctx.Err() != nil {
			return false, false
		}
		if node.Hierarchy == nil || node.IsInvisible {
			continue
		}
		key := rank{node.Hierarchy, node.HierarchyLevel()}
		if _, ok := ranks[key]; ok {
			return true, true
		}
		ranks[key] = boundary{}
	}
	if len(ranks) == 0 {
		return false, false
	}
	for _, e := range g.Edges {
		if ctx.Err() != nil {
			return false, false
		}
		h := e.From.Hierarchy
		if h == nil || h != e.To.Hierarchy {
			continue
		}
		a, b := e.From.HierarchyLevel(), e.To.HierarchyLevel()
		if a == b {
			continue
		}
		// A long edge adds another lane on an interior rank, even when
		// the completed graph has only one real node per level.
		if max(a, b)-min(a, b) > 1 {
			return true, false
		}
		key := rank{h, min(a, b)}
		gap := ranks[key]
		gap.edges++
		gap.labeled = gap.labeled || e.Label != nil
		ranks[key] = gap
	}
	for _, gap := range ranks {
		if gap.edges == 1 && !gap.labeled {
			return true, false
		}
	}
	return false, false
}
