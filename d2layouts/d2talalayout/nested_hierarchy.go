package d2talalayout

import (
	"context"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/engine"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
	"github.com/d2lang/d2/lib/geo"
)

func considerNestedHierarchy(ctx context.Context, source *d2graph.Graph, input seedInput, incumbent seedResult, budget *hierarchyTrialBudget) (seedResult, error) {
	return refineSeedResult(ctx, incumbent, func() (seedResult, error) {
		// The channel solver places terminals on rectangular faces. Corners,
		// badges, icons and paint outside those faces need their rendered geometry.
		if !engine.HasNestedHierarchy(incumbent.graph) || !supportsRefinementStyles(source) || !budget.take() {
			return incumbent, nil
		}
		order := make(map[layoutgraph.EntityID]int, len(source.Objects))
		for i, n := range source.Objects {
			// Constant near positions are handled outside the core engine and
			// do not produce a node-to-node Nears entry in its layout graph.
			if n.NearKey != nil {
				return incumbent, nil
			}
			order[input.bindings.objectIDs[n]] = i
		}
		g, err := engine.NestedHierarchyCandidate(ctx, incumbent.graph, order)
		if err != nil || g == incumbent.graph {
			return incumbent, err
		}
		candidate, err := evaluateSeedResult(ctx, input, g)
		if err != nil {
			return incumbent, err
		}
		before, err := quality.Inspect(ctx, incumbent.graph)
		if err != nil {
			return incumbent, err
		}
		after, err := quality.Inspect(ctx, g)
		if err != nil {
			return incumbent, err
		}
		if after.HiddenTerminals > before.HiddenTerminals || after.NodeOverlaps > before.NodeOverlaps || after.RouteObstructions > before.RouteObstructions || after.TextOcclusions > before.TextOcclusions || after.Crossings > before.Crossings {
			return incumbent, nil
		}
		if more := after.InteriorCrossings - before.InteriorCrossings; more > 0 {
			// One unambiguous crossing may replace a false shared shaft. Allow
			// this exchange only when both the drawing and its wires get smaller.
			if candidate.score.area >= incumbent.score.area || after.RouteLength >= before.RouteLength {
				return incumbent, nil
			}
			old, err := routing.UnrelatedSharedPairs(ctx, incumbent.graph)
			if err != nil {
				return incumbent, err
			}
			updated, err := routing.UnrelatedSharedPairs(ctx, g)
			if err != nil {
				return incumbent, err
			}
			if int64(old-updated) < more {
				return incumbent, nil
			}
		}
		from, separatedBefore := nestedForwardEdges(incumbent.graph)
		to, separatedAfter := nestedForwardEdges(g)
		if to < from {
			return incumbent, nil
		}
		// Two centers can be ordered while their faces still overlap along
		// the flow axis. Prefer a smaller drawing that gives more edges a
		// genuine forward rank boundary at the same number of forward pairs.
		clearerRanks := separatedAfter > separatedBefore && candidate.score.area < incumbent.score.area
		moreForward := to > from
		if candidate.score.penalty > incumbent.score.penalty && !declaresDirection(g) {
			// With no direction declared, "forward" is only an assumed downward
			// reading order. It does not justify a drawing that scores worse on
			// bends, crossings and labels.
			moreForward, clearerRanks = false, false
		}
		if moreForward || clearerRanks || candidate.score.compare(incumbent.score) < 0 || (candidate.score.area < incumbent.score.area && routing.NestedWireCost(g) <= routing.NestedWireCost(incumbent.graph)) {
			candidate.seed = incumbent.seed
			return candidate, nil
		}
		return incumbent, nil
	})
}

func declaresDirection(g *layoutgraph.Graph) bool {
	for _, direction := range g.Directions {
		if direction != geo.NONE {
			return true
		}
	}
	return false
}

// A cross-frame arrow follows the direction in its lowest enclosing scope,
// inheriting the direction of the nearest ancestor with an explicit setting.
func nestedForwardEdges(g *layoutgraph.Graph) (forward, separated int) {
	for _, e := range g.Edges {
		a, b, ok := e.DirectedEndpoints()
		if !ok || a == b || e.IsInvisible {
			continue
		}
		parent := a.NearestSharedAncestor(b)
		dir := g.Direction(parent)
		for dir == geo.NONE && parent != nil {
			parent = parent.Container
			dir = g.Direction(parent)
		}
		if dir == geo.NONE {
			dir = geo.Bottom
		}
		x, y := a.Center(), b.Center()
		distance, extent := y.Y-x.Y, (a.Height+b.Height)/2
		if dir.IsHorizontal() {
			distance, extent = y.X-x.X, (a.Width+b.Width)/2
		}
		if dir == geo.Left || dir == geo.Top {
			distance = -distance
		}
		if distance > 0 {
			forward++
			if distance >= extent {
				separated++
			}
		}
	}
	return forward, separated
}
