package d2talalayout

import (
	"context"
	"math"
	"strconv"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/labeling"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placement"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/lib/label"
)

func rawRouteLength(g *layoutgraph.Graph) float64 {
	total := 0.0
	for _, e := range g.Edges {
		if e.IsInvisible {
			continue
		}
		for i := 1; i < len(e.Points); i++ {
			a, b := e.Points[i-1], e.Points[i]
			total += math.Hypot(b.X-a.X, b.Y-a.Y)
		}
	}
	return total
}

// grewShape reports whether a shape that holds no other is wider or taller in
// after than in before, of which after is a copy.
func grewShape(before, after *layoutgraph.Graph) bool {
	for i, n := range after.Nodes {
		if i < len(before.Nodes) && !n.IsContainer() && (n.Width > before.Nodes[i].Width || n.Height > before.Nodes[i].Height) {
			return true
		}
	}
	return false
}

func considerHierarchyVisibility(ctx context.Context, g *d2graph.Graph, input seedInput, best seedResult) (seedResult, error) {
	if len(best.graph.Nodes) == 0 || best.graph.Nodes[0].Hierarchy == nil {
		return best, nil
	}
	corners := make(map[layoutgraph.EntityID]float64)
	for _, o := range g.Objects {
		if o.IsGridDiagram() || o.IsSequenceDiagram() || o.NearKey != nil || o.Link != nil || o.Tooltip != nil || refinementShapeStyle(g, o).DoubleBorder != nil {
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
		// Giving the ends of the connections room on a face can grow a
		// shape, which it may not (placement.KeepShapeSizes).
		if placement.KeepsShapeSizes(ctx) && !gateOpen(ctx, "visibility") && grewShape(best.graph, trial) {
			return best, nil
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
		if err != nil || rawRouteLength(trial) > rawRouteLength(best.graph) {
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
