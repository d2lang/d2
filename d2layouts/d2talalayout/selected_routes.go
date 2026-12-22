package d2talalayout

import (
	"context"
	"slices"
	"strconv"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placementcost"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/quality"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/routing"
	"github.com/d2lang/d2/lib/geo"
)

// These optional moves check layout-time geometry. D2-only decorations such as
// badge boxes and rounded corners can occupy space absent from that model.
func supportsRouteRefinements(g *d2graph.Graph) bool {
	if len(g.Edges) == 0 || len(g.Edges) > 256 || len(g.Objects) > 256 {
		return false
	}
	return supportsRefinementStyles(g)
}

func supportsRefinementStyles(g *d2graph.Graph) bool {
	return supportsStyles(g, false, 0)
}

func supportsNestedStyles(g *d2graph.Graph) bool {
	return supportsStyles(g, true, 0)
}

// Nested placement reserves room for shape icons and leaf modifiers.
// A title detour may also use a rounded shape when all candidate ports
// stay at least the corner radius away from its corners.
func supportsStyles(g *d2graph.Graph, nested bool, cornerInset float64) bool {
	for _, n := range g.Objects {
		style := refinementShapeStyle(g, n)
		allowModifier := nested && len(n.ChildrenArray) == 0
		if radius := style.BorderRadius; radius != nil {
			if cornerInset == 0 || radius.TweenOffset != 0 {
				return false
			}
			v, err := strconv.ParseFloat(radius.Value, 64)
			if err != nil || !(v >= 0 && v <= cornerInset) {
				return false
			}
		}
		if (n.Icon != nil && !nested) || n.Link != nil || n.Tooltip != nil ||
			style.DoubleBorder != nil || style.StrokeWidth != nil || style.Shadow != nil ||
			(!allowModifier && (style.ThreeDee != nil || style.Multiple != nil)) {
			return false
		}
	}
	for _, e := range g.Edges {
		style := refinementEdgeStyle(g, e.Style)
		if e.HasIcon() || e.Tooltip != nil || e.Link != nil || style.Shadow != nil || style.BorderRadius != nil || e.ZIndex != 0 ||
			style.StrokeWidth != nil {
			return false
		}
	}
	return true
}

func refineSelectedRoutes(ctx context.Context, g *layoutgraph.Graph) error {
	if err := refineSelectedGeometry(ctx, g); err != nil {
		return err
	}
	if slices.ContainsFunc(g.Nodes, func(n *layoutgraph.Node) bool { return n.Hierarchy != nil }) {
		// The optional channel pass rolls back its own graph changes on
		// failure. A complete selected drawing survives a rejected trial.
		if err := routing.SeparateHierarchyTracks(ctx, g); err != nil {
			return ctx.Err()
		}
		if err := routing.AlignHierarchyArrivals(ctx, g); err != nil {
			return ctx.Err()
		}
	}
	return nil
}

func refineSelectedGeometry(ctx context.Context, g *layoutgraph.Graph) (err error) {
	hierarchy := slices.ContainsFunc(g.Nodes, func(n *layoutgraph.Node) bool { return n.Hierarchy != nil })
	pair := routing.CanRefineLabeledLanes(g)
	// Each stage installs a new slice when changing a route. Keep the old
	// headers so even a failed or interrupted final inspection is reversible.
	original := make([][]*geo.Point, len(g.Edges))
	for i, e := range g.Edges {
		original[i] = e.Points
	}
	restore := func() {
		for i, e := range g.Edges {
			e.Points = original[i]
		}
	}
	accepted := false
	defer func() {
		// An optional stage or inspection may exhaust its own budget. Only
		// caller cancellation invalidates the complete selected layout.
		err = ctx.Err()
		if recover() != nil || !accepted || err != nil {
			restore()
		}
	}()
	if hierarchy {
		if err := routing.RefineHierarchyCorridors(ctx, g); err != nil {
			return err
		}
		if err := routing.RefineHierarchyFanPorts(ctx, g); err != nil {
			return err
		}
	} else if !g.IsRootHierarchy && !slices.ContainsFunc(g.Nodes, func(n *layoutgraph.Node) bool { return n.ForceHierarchy }) {
		if err := routing.RefineOrdinaryLabelRoutes(ctx, g); err != nil {
			return err
		}
		if err := routing.RefineOrdinaryDetours(ctx, g); err != nil {
			return err
		}
		if err := routing.RefineOrdinaryFanLanes(ctx, g, g.Edges); err != nil {
			return err
		}
	}
	if pair {
		routing.RefineLabeledLanes(g)
	}
	changed := false
	for i, e := range g.Edges {
		if !slices.Equal(original[i], e.Points) {
			changed = true
			break
		}
	}
	if !changed {
		accepted = true
		return nil
	}
	after, err := quality.Inspect(ctx, g)
	if err != nil {
		return err
	}
	refined := make([][]*geo.Point, len(g.Edges))
	for i, e := range g.Edges {
		refined[i] = e.Points
	}
	restore()
	before, err := quality.Inspect(ctx, g)
	if err != nil {
		return err
	}
	if after.Crossings <= before.Crossings && after.InteriorCrossings <= before.InteriorCrossings &&
		after.HiddenTerminals <= before.HiddenTerminals && after.RouteObstructions <= before.RouteObstructions && after.TextOcclusions <= before.TextOcclusions {
		for i, e := range g.Edges {
			e.Points = refined[i]
		}
		accepted = true
	}
	return nil
}

// Finish the selected placement before comparing any deferred spacing alternative.
func finishSelectedLayout(ctx context.Context, graph *d2graph.Graph, input seedInput, best seedResult, refineRoutes bool) (seedResult, error) {
	var err error
	if err := orderEquivalentBranchSlots(ctx, graph, best); err != nil {
		return seedResult{}, err
	}
	if refineRoutes {
		if err := refineSelectedRoutes(ctx, best.graph); err != nil {
			return seedResult{}, err
		}
	}
	if graph.IsWholeLayout() {
		tightenPinnedNear(graph, best)
		clearPinnedFrameNeighbor(graph, best.graph)
		clearIsolatedFrameDecoration(graph, best.graph)
		clearCrowdedCaptions(graph, best.graph)
		clearStepConnectorDecorations(graph, best.graph)
		if refineRoutes && hasCompetingTreeCaptions(best.graph) && supportsTreeCaptionComparison(graph) {
			if err := routing.RefineCrowdedTreeFace(ctx, best.graph); err != nil {
				return seedResult{}, err
			}
			clearPackedTreeTile(graph, best.graph)
		}
		best, err = considerHandoffs(ctx, graph, input, best)
		if err != nil {
			return seedResult{}, err
		}
		best, err = considerCenteredBranches(ctx, graph, input, best)
		if err != nil {
			return seedResult{}, err
		}
	}
	best, err = considerHierarchyVisibility(ctx, graph, input, best)
	if err != nil {
		return seedResult{}, err
	}
	if refineRoutes {
		if err := routing.RefineSiblingFans(ctx, best.graph, input.graph); err != nil {
			return seedResult{}, err
		}
		if err := routing.OpenHierarchyArrowTurns(ctx, best.graph); err != nil {
			return seedResult{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		return seedResult{}, err
	}
	if best.graph != nil {
		best.flags &^= seedHasMetrics
		if score, err := quality.Evaluate(ctx, best.graph); err == nil && isFiniteResultNumber(score.Penalty) {
			penalty := score.Penalty
			if anchorCrossings, err := placementcost.NestedAnchorCrossings(ctx, best.graph); err == nil && anchorCrossings > 0 {
				penalty += float64(anchorCrossings)
			}
			if metrics, err := quality.Inspect(ctx, best.graph); err == nil {
				best.score = layoutScore{
					hardDefects: metrics.NodeOverlaps + metrics.RouteObstructions,
					penalty:     penalty, area: score.Area, skew: score.Skew,
				}
				best.metrics = metrics
				best.flags |= seedHasMetrics
			}
		}
	}
	return best, nil
}
