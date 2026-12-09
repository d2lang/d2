package d2talalayout

import (
	"context"
	"math"
	"strconv"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
)

// Count junctions on a continuous horizontal path. A straight input and
// output on opposite corners still make the reader switch tracks.
func straightHandoffs(g *layoutgraph.Graph) int {
	arrivals := make(map[*layoutgraph.Node][]float64)
	departures := make(map[*layoutgraph.Node][]float64)
	for _, e := range g.Edges {
		a, b, ok := e.DirectedEndpoints()
		if !ok || len(e.Points) != 2 || e.Points[0].Y != e.Points[1].Y {
			continue
		}
		y := e.Points[0].Y
		arrivals[b] = append(arrivals[b], y)
		departures[a] = append(departures[a], y)
	}
	count := 0
next:
	for n, ys := range arrivals {
		for _, y := range ys {
			for _, z := range departures[n] {
				if math.Abs(y-z) <= 1 {
					count++
					continue next
				}
			}
		}
	}
	return count
}

// A handoff path crosses the interiors of several frames. Judge an entire
// placement after routing, since a straight handoff can move a bend upstream.
func considerHandoffPaths(ctx context.Context, source *d2graph.Graph, input seedInput, best seedResult) (seedResult, error) {
	root := source.Root
	if (root.Direction.Value != "right" && root.Direction.Value != "left") ||
		root.GridColumns != nil || root.GridRows != nil || root.WidthAttr != nil || root.HeightAttr != nil ||
		len(source.Objects) > hierarchy.MaxGroupedHandoffItems || len(source.Edges) > hierarchy.MaxGroupedHandoffItems ||
		len(best.graph.Containers) < 3 ||
		len(source.Edges) < 4 || best.graph.IsTweenSample || !canFinishSpacing(source) {
		return best, nil
	}
	order := make(map[layoutgraph.EntityID]int, len(source.Objects))
	for i, o := range source.Objects {
		s := refinementShapeStyle(source, o)
		if o.GridColumns != nil || o.GridRows != nil || o.NearKey != nil || o.Left != nil || o.Top != nil ||
			o.Direction.Value != "" && o.Direction.Value != root.Direction.Value || o.LabelPosition != nil || o.Attributes.LabelPosition != nil ||
			o.Link != nil || o.Icon != nil || o.Tooltip != nil || s.DoubleBorder != nil || s.Shadow != nil || s.StrokeWidth != nil || s.ThreeDee != nil {
			return best, nil
		}
		if s.BorderRadius != nil {
			radius, err := strconv.Atoi(s.BorderRadius.Value)
			if err != nil || radius > 10 || s.BorderRadius.TweenOffset != 0 {
				return best, nil
			}
		}
		order[input.bindings.objectIDs[o]] = i
	}
	for _, e := range source.Edges {
		s := refinementEdgeStyle(source, e.Style)
		if e.SrcArrowhead != nil || e.DstArrowhead != nil || e.LabelPosition != nil || e.Attributes.LabelPosition != nil || e.LabelPercentage != nil ||
			e.Link != nil || e.Tooltip != nil || e.ZIndex != 0 || s.Shadow != nil || s.BorderRadius != nil || s.StrokeWidth != nil {
			return best, nil
		}
	}
	return refineSeedResult(ctx, best, func() (seedResult, error) {
		g, err := engine.HandoffPathCandidate(ctx, best.graph, order)
		if err != nil || g == best.graph || !pathFrameClearance(g, layoutgraph.MinRouteNodeClearance) {
			return best, err
		}
		a, err := quality.Inspect(ctx, best.graph)
		if err != nil {
			return best, err
		}
		b, err := quality.Inspect(ctx, g)
		if err != nil {
			return best, err
		}
		if b.NodeOverlaps != 0 || b.HiddenTerminals != 0 || b.RouteObstructions != 0 || b.TextOcclusions != 0 ||
			b.Crossings > a.Crossings || b.InteriorCrossings > a.InteriorCrossings || b.RouteLength >= a.RouteLength {
			return best, nil
		}
		before, oldBends := bandConnections(best.graph)
		after, newBends := bandConnections(g)
		if after <= before || straightHandoffs(g) <= straightHandoffs(best.graph) {
			return best, nil
		}
		// The local fan branches can need more turns. Charge each extra
		// turn one ordinary node-to-node clearance in saved wire.
		if newBends > oldBends && totalVisibleRouteLength(best.graph)-totalVisibleRouteLength(g) < float64(newBends-oldBends)*layoutgraph.ConnectedNodeGap {
			return best, nil
		}
		for _, e := range g.Edges {
			for i := 1; i < len(e.Points); i++ {
				prev, next := e.Points[i-1], e.Points[i]
				if math.Hypot(next.X-prev.X, next.Y-prev.Y) < finishMinSegment(e, i) {
					return best, nil
				}
			}
		}
		preserved, err := routing.PreservesSharedShafts(ctx, best.graph, g)
		if err != nil || !preserved {
			return best, err
		}
		// Include silhouettes whose bounding boxes the ordinary rectangular
		// overlap count does not measure.
		prev, err := quality.InspectLoopClearance(ctx, best.graph)
		if err != nil {
			return best, err
		}
		next, err := quality.InspectLoopClearance(ctx, g)
		if err != nil || !next.Preserves(prev) {
			return best, err
		}
		cand, err := evaluateSeedResult(ctx, input, g)
		if err != nil || cand.score.area >= best.score.area {
			return best, err
		}
		cand.seed = best.seed
		return cand, nil
	})
}
