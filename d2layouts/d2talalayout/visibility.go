package d2talalayout

import (
	"context"
	"strconv"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/labeling"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/lib/label"
)

func considerHierarchyVisibility(ctx context.Context, g *d2graph.Graph, input seedInput, best seedResult) (seedResult, error) {
	if len(best.graph.Nodes) == 0 || best.graph.Nodes[0].Hierarchy == nil {
		return best, nil
	}
	corners := make(map[layoutgraph.EntityID]float64)
	for _, o := range g.Objects {
		if o.GridRows != nil || o.GridColumns != nil || o.IsSequenceDiagram() || o.NearKey != nil || o.Link != nil || o.Tooltip != nil || refinementShapeStyle(g, o).DoubleBorder != nil {
			return best, nil
		}
		if stroke := o.Style.StrokeWidth; stroke != nil {
			width, err := strconv.ParseFloat(stroke.Value, 64)
			if err != nil || width > 2 {
				return best, nil
			}
		}
		if radius := o.Style.BorderRadius; radius != nil {
			r, err := strconv.ParseFloat(radius.Value, 64)
			if err != nil {
				return best, nil
			}
			corners[input.bindings.objectIDs[o]] = r
		}
	}
	for _, edge := range g.Edges {
		if edge.SrcArrowhead != nil || edge.DstArrowhead != nil || edge.HasIcon() || edge.Tooltip != nil || edge.Link != nil ||
			inactiveStyle(edge.Style.Shadow) != nil || defaultNumber(edge.Style.StrokeWidth, 1.5) != nil {
			return best, nil
		}
	}
	return refineSeedResult(ctx, best, func() (seedResult, error) {
		trial, err := hierarchy.StraightVisibility(ctx, best.graph, input.graph, corners)
		if err != nil || trial == best.graph {
			return best, err
		}
		var labels []*layoutgraph.Edge
		for i, e := range trial.Edges {
			if e.Label != nil {
				if best.graph.Edges[i].Label.PositionFixed() || e.IsLoop() {
					e.Label.FixPosition()
				} else {
					e.Label.Position = label.Unset
					e.LabelPercentage = 0
				}
				labels = append(labels, e)
			}
		}
		if len(labels) > 0 {
			if err := labeling.PlaceNewEdges(ctx, trial, labels); err != nil {
				return best, err
			}
		}
		after, err := quality.Inspect(ctx, trial)
		if err != nil || after.HiddenTerminals != 0 || after.TextOcclusions != 0 || after.RouteObstructions != 0 || after.NodeOverlaps != 0 || after.InteriorCrossings != 0 {
			return best, err
		}
		before, err := quality.Inspect(ctx, best.graph)
		if err != nil || after.RouteLength > before.RouteLength {
			return best, err
		}
		candidate, err := evaluateSeedResult(ctx, input, trial)
		if err != nil {
			return best, err
		}
		if candidate.score.area > best.score.area {
			return best, nil
		}
		candidate.seed = best.seed
		return candidate, nil
	})
}
