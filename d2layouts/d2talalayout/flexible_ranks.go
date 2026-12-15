package d2talalayout

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
)

// Try at most one alternate crossing sweep and one alternate optimal ranking
// on small hierarchies. Sifting considers straight edges between rank slots;
// judge the resulting routes after their ports and orthogonal bends are known.
func considerFlexibleRanks(ctx context.Context, input seedInput, incumbent seedResult, budget *hierarchyTrialBudget) (seedResult, error) {
	if *budget == 0 || len(incumbent.graph.Nodes) > 128 || len(incumbent.graph.Edges) > 256 {
		return incumbent, ctx.Err()
	}
	ranks := make(map[*layoutgraph.Hierarchy]map[int]int)
	canReorder := false
	for _, n := range incumbent.graph.Nodes {
		if n.Hierarchy == nil {
			continue
		}
		row := ranks[n.Hierarchy]
		if row == nil {
			row = make(map[int]int)
			ranks[n.Hierarchy] = row
		}
		level := n.HierarchyLevel()
		row[level]++
		if row[level] > 1 && (row[level-1] > 1 || row[level+1] > 1) {
			canReorder = true
		}
	}
	if !canReorder {
		for _, e := range incumbent.graph.Edges {
			if e.From == nil || e.To == nil || e.From.Hierarchy == nil || e.From.Hierarchy != e.To.Hierarchy {
				continue
			}
			a, b := e.From.HierarchyLevel(), e.To.HierarchyLevel()
			if a > b {
				a, b = b, a
			}
			row := ranks[e.From.Hierarchy]
			for l := a + 1; l < b; l++ {
				row[l]++
				if row[l] > 1 && (row[l-1] > 1 || row[l+1] > 1) {
					canReorder = true
				}
			}
		}
	}
	if len(ranks) == 0 {
		return incumbent, ctx.Err()
	}
	beforeBacktrack, long, err := rankBacktracking(ctx, incumbent.graph)
	if err != nil || !long && !canReorder {
		return incumbent, err
	}
	before, err := quality.Inspect(ctx, incumbent.graph)
	if err != nil {
		// Inspection has its own work limit. A complete ordinary drawing is
		// still available when optional measurements exhaust their budget.
		return incumbent, ctx.Err()
	}
	try := func(best seedResult, opts engine.LayoutOptions) (seedResult, error) {
		if !budget.take() {
			return best, ctx.Err()
		}
		return refineSeedResult(ctx, best, func() (seedResult, error) {
			candidate, err := engine.Layout(ctx, input.graph, opts)
			if err != nil || candidate == nil || !sameRankedMembers(best.graph, candidate) {
				return best, err
			}
			backtrack, hasLong, err := rankBacktracking(ctx, candidate)
			if err != nil || backtrack > beforeBacktrack {
				return best, err
			}
			after, err := quality.Inspect(ctx, candidate)
			if err != nil {
				return best, err
			}
			if after.HiddenTerminals > before.HiddenTerminals {
				if err := refineSelectedRoutes(ctx, candidate); err != nil {
					return best, err
				}
				after, err = quality.Inspect(ctx, candidate)
				if err != nil {
					return best, err
				}
				backtrack, hasLong, err = rankBacktracking(ctx, candidate)
				if err != nil || backtrack > beforeBacktrack {
					return best, err
				}
			}
			if after.HiddenTerminals > before.HiddenTerminals || after.NodeOverlaps > before.NodeOverlaps || after.RouteObstructions > before.RouteObstructions ||
				after.TextOcclusions > before.TextOcclusions || after.Crossings > before.Crossings || after.InteriorCrossings > before.InteriorCrossings {
				return best, err
			}
			if opts.LatestHierarchyRanks {
				if backtrack >= beforeBacktrack || after.RouteLength >= before.RouteLength {
					return best, nil
				}
			} else if after.InteriorCrossings >= before.InteriorCrossings {
				return best, nil
			}
			selected, err := evaluateSeedResult(ctx, input, candidate)
			if err != nil {
				return best, err
			}
			selected.seed, selected.hierarchyOptions = opts.Seed, &opts
			before, beforeBacktrack, long = after, backtrack, hasLong
			return selected, nil
		})
	}
	opts := incumbent.hierarchyTrialOptions()
	opts.Seed = incumbent.seed
	best := incumbent
	if canReorder && before.InteriorCrossings > 0 {
		opts.ReorderHierarchyLayers = true
		best, err = try(best, opts)
		if err != nil {
			return best, err
		}
		opts.ReorderHierarchyLayers = best.graph != incumbent.graph
	}
	if long {
		opts.LatestHierarchyRanks = true
		next, err := try(best, opts)
		if err != nil {
			return next, err
		}
		if next.graph == best.graph && opts.CompactHierarchyChannels {
			opts.CompactHierarchyChannels = false
			return try(best, opts)
		}
		return next, nil
	}
	return best, ctx.Err()
}

func sameRankedMembers(before, after *layoutgraph.Graph) bool {
	ranked := make(map[layoutgraph.EntityID]bool)
	for _, n := range after.Nodes {
		ranked[n.ID] = n.Hierarchy != nil
	}
	for _, n := range before.Nodes {
		if (n.Hierarchy != nil) != ranked[n.ID] {
			return false
		}
	}
	return true
}

func rankBacktracking(ctx context.Context, g *layoutgraph.Graph) (float64, bool, error) {
	var total float64
	var long bool
	members := make(map[*layoutgraph.Hierarchy][]*layoutgraph.Node)
	for _, n := range g.Nodes {
		if n.Hierarchy != nil {
			members[n.Hierarchy] = append(members[n.Hierarchy], n)
		}
	}
	horizontal := make(map[*layoutgraph.Hierarchy]bool, len(members))
	for h, nodes := range members {
		horizontal[h] = hierarchy.IsHorizontal(nodes)
	}
	for _, edge := range g.Edges {
		if err := ctx.Err(); err != nil {
			return 0, false, err
		}
		if edge.IsInvisible || edge.IsCurve || edge.From.Hierarchy == nil || edge.From.Hierarchy != edge.To.Hierarchy {
			continue
		}
		from, to, directed := edge.DirectedEndpoints()
		if !directed || from.HierarchyLevel() >= to.HierarchyLevel() {
			continue
		}
		a, b := edge.From.Center(), edge.To.Center()
		isHorizontal := horizontal[from.Hierarchy]
		axis := b.Y - a.Y
		if isHorizontal {
			axis = b.X - a.X
		}
		for i := 1; i < len(edge.Points); i++ {
			a, b := edge.Points[i-1], edge.Points[i]
			delta := b.Y - a.Y
			if isHorizontal {
				delta = b.X - a.X
			}
			if delta*axis < 0 {
				total += math.Abs(delta)
				long = long || to.HierarchyLevel()-from.HierarchyLevel() > 1
			}
		}
	}
	return total, long, ctx.Err()
}
