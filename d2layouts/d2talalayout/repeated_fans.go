package d2talalayout

import (
	"context"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
)

func considerRepeatedFans(ctx context.Context, source *d2graph.Graph, input seedInput, best seedResult) (seedResult, error) {
	g := input.graph
	if !source.IsWholeLayout() || source.Root.IsGridDiagram() || source.Root.IsSequenceDiagram() ||
		len(g.Containers[nil]) < 2 || len(g.Containers) < 3 || len(g.Edges) >= len(g.Nodes) ||
		source.Root.WidthAttr != nil || source.Root.HeightAttr != nil ||
		!supportsRouteRefinements(source) {
		return best, nil
	}
	for _, n := range source.Objects {
		if n.NearKey != nil || n.Top != nil || n.Left != nil || n.GridRows != nil || n.GridColumns != nil ||
			n.Attributes.LabelPosition != nil || n.ContentAspectRatio != nil || n.Language != "" {
			return best, nil
		}
	}
	return refineSeedResult(ctx, best, func() (seedResult, error) {
		trial, err := hierarchy.RepeatedFanCandidate(ctx, g)
		if err != nil || trial == g {
			return best, err
		}
		_, bends := bandConnections(trial)
		_, priorBends := bandConnections(best.graph)
		if bends >= priorBends {
			return best, nil
		}
		// A long row of disconnected peers can shrink the area and still
		// be harder to read. Keep the longest side within the old bounds.
		oldTL, oldBR := best.graph.BoundingBox()
		newTL, newBR := trial.BoundingBox()
		if max(newBR.X-newTL.X, newBR.Y-newTL.Y) > max(oldBR.X-oldTL.X, oldBR.Y-oldTL.Y) {
			return best, nil
		}
		after, err := quality.Inspect(ctx, trial)
		if err != nil || after.NodeOverlaps != 0 || after.RouteObstructions != 0 || after.InteriorCrossings != 0 ||
			after.TextOcclusions != 0 || after.HiddenTerminals != 0 || after.Crossings != 0 {
			return best, err
		}
		before, err := quality.Inspect(ctx, best.graph)
		if err != nil || after.RouteLength > before.RouteLength {
			return best, err
		}
		candidate, err := evaluateSeedResult(ctx, input, trial)
		if err != nil || candidate.score.area > best.score.area || candidate.score.compare(best.score) >= 0 {
			return best, err
		}
		candidate.seed = best.seed
		return candidate, nil
	})
}
