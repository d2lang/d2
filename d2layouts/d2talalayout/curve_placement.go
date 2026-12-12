package d2talalayout

import (
	"context"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
)

// The dense layout is fast and leaves little empty space. On a small drawing
// its tight ranks can leave nowhere to route a spline or put a label. Compare
// against the ordinary hierarchy placement, with curves in the same scopes.
// Never attempt the ordinary router on a large diagram or on a limits fallback.
func considerCurvePlacement(ctx context.Context, source *d2graph.Graph, input seedInput, seeds []int64, concurrency int, dense seedResult) (seedResult, error) {
	g := dense.graph
	// Require the full hierarchy placement allowance. Also cap each
	// dimension independently for wide sparse graphs and parallel bundles.
	if len(g.Nodes) > 36 || len(g.Edges) > 40 || hierarchyPlacementBudget(g) < 5 || len(g.Edges) < 2 {
		return dense, nil
	}
	if !comparableCurves(g) {
		return dense, nil
	}
	return refineSeedResult(ctx, dense, func() (seedResult, error) {
		before, err := measureCurvePlacement(ctx, g)
		if err != nil || before.crossings == 0 && before.labels == 0 && before.boxes == 0 && before.TextOcclusions == 0 {
			return dense, err
		}
		var trial seedResult
		if err := ordinaryLayout(ctx, source, input, seeds, concurrency, true, &trial); err != nil {
			return dense, err
		}
		if !comparableCurves(trial.graph) {
			return dense, nil
		}
		after, err := measureCurvePlacement(ctx, trial.graph)
		if err != nil || !after.improves(before) {
			return dense, err
		}
		return trial, nil
	})
}

// Keep special ports and decorations on their original paths. Bound the
// pairwise spline comparisons separately from the placement work.
func comparableCurves(g *layoutgraph.Graph) bool {
	points := 0
	for _, e := range g.Edges {
		points += len(e.Points)
		if points > 512 || !e.IsCurve || e.IsLoop() || e.IsInvisible || e.IsNestedProxy ||
			e.MovingIcon.Footprint != 0 || e.SourceArrowheadLabel != nil || e.TargetArrowheadLabel != nil ||
			e.Label != nil && e.Label.PositionFixed() {
			return false
		}
	}
	return true
}

type curveMeasure struct {
	quality.Metrics
	crossings           int64
	labels, boxes, tips int
	area, wire          float64
}

// Inspect handles shape and text overlap. Its straight segment checks skip
// curves, so measure the sampled strokes separately.
func measureCurvePlacement(ctx context.Context, g *layoutgraph.Graph) (curveMeasure, error) {
	m, err := quality.Inspect(ctx, g)
	if err != nil {
		return curveMeasure{}, err
	}
	q := curveMeasure{Metrics: m}
	q.area, _ = layoutGraphAreas(g)
	q.tips, _ = alternativePorts(g)
	q.crossings = hierarchy.CountGeometricCrossings(g)
	q.labels, q.boxes, q.wire = hierarchy.CurveClearance(g)
	return q, nil
}

// Preserve the compact layout on ties. Require the alternate curves to clear
// every caption even when the total number of obstructions would fall.
func (a curveMeasure) improves(b curveMeasure) bool {
	if a.area > b.area*1.6 || a.wire > b.wire*1.4 {
		return false
	}
	if a.tips > b.tips || a.NodeOverlaps > b.NodeOverlaps || a.TextOcclusions > b.TextOcclusions ||
		a.boxes > b.boxes || a.labels > 0 || a.crossings > b.crossings {
		return false
	}
	return a.crossings < b.crossings || a.labels < b.labels || a.boxes < b.boxes || a.TextOcclusions < b.TextOcclusions
}
