package d2talalayout

import (
	"context"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
)

// Compare complete paths: the common rows must earn their extra corners
// through a smaller drawing and shorter routes, with no shared arrivals.
func considerParallelStages(ctx context.Context, source *d2graph.Graph, input seedInput, best seedResult) (seedResult, error) {
	g := input.graph
	if !hierarchy.MayHaveParallelStages(g) || !canFinishSpacing(source) {
		return best, nil
	}
	root := source.Root
	if root.IsNonOrthogonalHierarchy() || root.GridRows != nil || root.GridColumns != nil || root.WidthAttr != nil || root.HeightAttr != nil ||
		root.Direction.Value != "" && root.Direction.Value != "down" || !supportsRefinementStyles(source) {
		return best, nil
	}
	for _, e := range source.Edges {
		if e.SrcArrowhead != nil || e.DstArrowhead != nil {
			return best, nil
		}
	}
	for _, n := range source.Objects {
		if n.IsNonOrthogonalHierarchy() || n.Direction.Value != "" || n.NearKey != nil || n.Left != nil || n.Top != nil ||
			n.GridRows != nil || n.GridColumns != nil || n.LabelPosition != nil || n.Attributes.LabelPosition != nil {
			return best, nil
		}
	}
	return refineSeedResult(ctx, best, func() (seedResult, error) {
		trial, err := hierarchy.ParallelStageCandidate(ctx, g)
		if err != nil || trial == nil {
			return best, err
		}
		cand, err := evaluateSeedResult(ctx, input, trial)
		if err != nil {
			return best, err
		}
		m := cand.metrics
		if m.HiddenTerminals != 0 || m.NodeOverlaps != 0 || m.RouteObstructions != 0 || m.TextOcclusions != 0 ||
			m.Crossings != 0 || m.InteriorCrossings != 0 {
			return best, nil
		}
		if cand.score.area >= best.score.area || routing.NestedWireCost(trial) >= routing.NestedWireCost(best.graph) {
			return best, nil
		}
		cand.seed = best.seed
		return cand, nil
	})
}
