package routing

import (
	"context"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
)

// PreservesSharedShafts checks whether any pair of independent connections
// would coincide for longer on a replacement placement. Only compare
// rectilinear routes, whose shared segments the overlap calculation measures.
// Edge IDs remain stable when re-layout changes route or edge order.
func PreservesSharedShafts(ctx context.Context, before, after *layoutgraph.Graph) (bool, error) {
	guard, err := newRouteWorkGuard(ctx, "Comparing shared route shafts", maxRouteStageWorkUnits)
	if err != nil {
		return false, err
	}
	old := make(map[layoutgraph.EntityID]*layoutgraph.Edge, len(before.Edges))
	for _, e := range before.Edges {
		old[e.ID] = e
	}
	length := func(a, b *layoutgraph.Edge) (float64, error) {
		var shared float64
		for i := 1; i < len(a.Points); i++ {
			for j := 1; j < len(b.Points); j++ {
				if err := guard.step(); err != nil {
					return 0, err
				}
				shared += balanceCollinearOverlap(a.Points[i-1], a.Points[i], b.Points[j-1], b.Points[j])
			}
		}
		return shared, nil
	}
	for i, a := range after.Edges {
		if a.IsInvisible {
			continue
		}
		prior := old[a.ID]
		if a.IsCurve || prior == nil || prior.IsCurve {
			return false, nil
		}
		if err := guard.add(uint64(len(a.Points) + len(prior.Points))); err != nil {
			return false, err
		}
		if !shortcutOrthogonal(a.Points) || !shortcutOrthogonal(prior.Points) {
			return false, nil
		}
		for _, b := range after.Edges[:i] {
			if err := guard.step(); err != nil {
				return false, err
			}
			if b.IsInvisible {
				continue
			}
			next, err := length(a, b)
			if err != nil {
				return false, err
			}
			if next == 0 {
				continue
			}
			previous, err := length(prior, old[b.ID])
			if err != nil || next > previous {
				return false, err
			}
		}
	}
	return true, ctx.Err()
}
