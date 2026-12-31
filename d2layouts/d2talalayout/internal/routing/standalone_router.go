package routing

import (
	"context"
	"fmt"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/labeling"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

func hasCompleteEdgeRoute(edge *layoutgraph.Edge) bool {
	if len(edge.Points) < 2 {
		return false
	}
	for _, point := range edge.Points {
		if point == nil {
			return false
		}
	}
	return true
}

func RouteEdges(ctx context.Context, g *layoutgraph.Graph, edges []*layoutgraph.Edge) error {
	return routeEdgesWithBudgets(ctx, g, edges, defaultOVGBuildLimits(), maxRouteStageWorkUnits)
}

func routeEdgesWithBudgets(ctx context.Context, g *layoutgraph.Graph, edges []*layoutgraph.Edge, ovgLimits ovgBuildLimits, workLimit uint64) error {
	if g == nil {
		return fmt.Errorf("cannot route edges on a nil graph")
	}
	if ctx == nil {
		return fmt.Errorf("cannot route edges without a context")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Reject caller-owned selections before using their length as an allocation
	// hint. Accepted selections are charged again inside the atomic boundary.
	if int64(len(edges)) > layoutgraph.MaxTopologyReferences {
		return fmt.Errorf("TALA EdgeRouting selected edge references exceed limit %d", layoutgraph.MaxTopologyReferences)
	}
	if err := layoutgraph.Validate(ctx, "RouteEdges", g); err != nil {
		return err
	}
	if len(edges) == 0 {
		return nil
	}
	if len(g.Nodes) == 0 {
		return fmt.Errorf("cannot route edges on an empty graph")
	}
	// A valid selection is duplicate-free and contains only graph edges, so it
	// can never be larger than the graph inventory. Check before map allocation.
	if len(edges) > len(g.Edges) {
		return fmt.Errorf("selected edge count %d exceeds graph edge count %d", len(edges), len(g.Edges))
	}

	graphNodes := make(map[*layoutgraph.Node]struct{}, len(g.Nodes))
	for index, node := range g.Nodes {
		if node == nil {
			return fmt.Errorf("graph node at index %d is nil", index)
		}
		graphNodes[node] = struct{}{}
	}
	graphEdges := make(map[*layoutgraph.Edge]struct{}, len(g.Edges))
	for index, edge := range g.Edges {
		if edge == nil {
			return fmt.Errorf("graph edge at index %d is nil", index)
		}
		if edge.From == nil || edge.To == nil || edge.From.TopLeft == nil || edge.To.TopLeft == nil {
			return fmt.Errorf("graph edge %d has unplaced or missing endpoints", edge.IDValue())
		}
		if _, ok := graphNodes[edge.From]; !ok {
			return fmt.Errorf("graph edge %d source node does not belong to the graph", edge.IDValue())
		}
		if _, ok := graphNodes[edge.To]; !ok {
			return fmt.Errorf("graph edge %d target node does not belong to the graph", edge.IDValue())
		}
		graphEdges[edge] = struct{}{}
	}
	selected := make(map[*layoutgraph.Edge]struct{}, len(edges))
	for _, edge := range edges {
		if edge == nil {
			return fmt.Errorf("cannot route a nil edge")
		}
		if _, ok := graphEdges[edge]; !ok {
			return fmt.Errorf("edge %d does not belong to the graph", edge.IDValue())
		}
		if _, duplicate := selected[edge]; duplicate {
			return fmt.Errorf("edge %d was selected more than once", edge.IDValue())
		}
		selected[edge] = struct{}{}
	}
	for _, edge := range g.Edges {
		if _, ok := selected[edge]; ok {
			continue
		}
		if !hasCompleteEdgeRoute(edge) {
			return fmt.Errorf("unselected edge %d has no complete route", edge.IDValue())
		}
	}

	// Standalone routing is one API transaction and one aggregate post-routing
	// work budget. OVG construction and label placement retain their independent
	// derived-resource guards inside this exact rollback boundary.
	return runAtomicRouteStageAfterPreflight(ctx, "EdgeRouting", g, edges, workLimit, func(guard *routeWorkGuard) error {
		if err := guard.add(uint64(len(g.Nodes))); err != nil {
			return err
		}
		g.ComputeCellSize()
		if ok, err := tryAdjacentGridRoutes(g, edges, guard); err != nil {
			return err
		} else if ok {
			return finishStandaloneRoutes(ctx, g, edges, nil, guard)
		}
		if ok, err := tryGridPanelRoutes(g, edges, guard); err != nil {
			return err
		} else if ok {
			if err := labeling.PlaceNewEdges(ctx, g, edges); err != nil {
				return err
			}
			return guard.finish()
		}

		// A placed grid reserves its own title band. Give the search
		// a chance to go around the title before trying a side entry.
		titledGrid := func(n *layoutgraph.Node) bool {
			return n != nil && n.GridFrame && hasPlacedContainerInsideTitle(n)
		}
		for _, e := range edges {
			if e.From.Container != e.To.Container && (titledGrid(e.From.Container) || titledGrid(e.To.Container)) {
				ctx = WithAvoidNodeLabels(ctx)
				break
			}
		}
		ovg, err := routeAdditionalEdgesWithLimits(ctx, g, edges, ovgLimits)
		if err != nil {
			return err
		}
		if err := guard.step(); err != nil {
			return err
		}

		for _, edge := range edges {
			if err := guard.step(); err != nil {
				return err
			}
			if edge.IsLoop() || edge.IsCurve || len(edge.Points) < 5 {
				continue
			}
			for changed := true; changed; {
				unlooped, ok, err := unloopSelfCrossingOrthogonal(edge, edge.Points, guard)
				if err != nil {
					return err
				}
				changed = ok
				if ok {
					edge.Points = unlooped
				}
			}
		}
		unselectedEdges := make([]*layoutgraph.Edge, 0, len(g.Edges))
		for _, edge := range g.Edges {
			if err := guard.step(); err != nil {
				return err
			}
			if _, isSelected := selected[edge]; !isSelected {
				unselectedEdges = append(unselectedEdges, edge)
			}
		}
		existingLabelBoxes, err := newRouteLabelBoxes(nil, unselectedEdges, nil, guard)
		if err != nil {
			return err
		}
		containerTitles, err := collectVisibleContainerTitleBoxes(g, guard)
		if err != nil {
			return err
		}
		var approachLabels *routeLabelBoxes
		for _, edge := range edges {
			if edge.IsLoop() || edge.HasTableColumn() {
				if err := guard.step(); err != nil {
					return err
				}
				continue
			}
			prevPoints := edge.Points
			prevEdgeLabelHits, err := existingLabelBoxes.pointsEdgeLabelHitCount(prevPoints, edge, guard)
			if err != nil {
				return err
			}
			prevTitleHits, err := pointsContainerTitleHitCount(prevPoints, edge, containerTitles, guard)
			if err != nil {
				return err
			}
			fallback := ovg.gridFallback[edge]
			if prevTitleHits > 0 && len(prevPoints) == 2 && (titledGrid(edge.From.Container) || titledGrid(edge.To.Container)) {
				if approachLabels == nil {
					approachLabels, err = newRouteLabelBoxes(g.Nodes, unselectedEdges, nil, guard)
					if err != nil {
						return err
					}
				}
				if err := tryTitleApproach(g, edge, approachLabels, guard); err != nil {
					return err
				}
				if len(edge.Points) != len(prevPoints) && (fallback == nil ||
					len(edge.Points) == 3 && gridEndsFit(edge, edge.Points)) {
					continue
				}
			}
			if fallback != nil {
				edge.Points = fallback
				continue
			}
			prevHits := prevEdgeLabelHits + prevTitleHits
			changed, err := tryStraightEdgeFallbackGuarded(g, edge, guard)
			if err != nil {
				return err
			}
			if changed {
				afterEdgeLabelHits, err := existingLabelBoxes.pointsEdgeLabelHitCount(edge.Points, edge, guard)
				if err != nil {
					return err
				}
				afterTitleHits, err := pointsContainerTitleHitCount(edge.Points, edge, containerTitles, guard)
				if err != nil {
					return err
				}
				if afterEdgeLabelHits+afterTitleHits > prevHits {
					edge.Points = prevPoints
				}
			}
		}

		// Balancing also locks special selected edges. Append them
		// after the unselected prefix already collected for labeling.
		lockedEdges := unselectedEdges
		regularEdges := make([]*layoutgraph.Edge, 0, len(edges))
		for _, edge := range edges {
			if err := guard.step(); err != nil {
				return err
			}
			if isSpecialEdgeForBalancing(g, edge) {
				lockedEdges = append(lockedEdges, edge)
				continue
			}
			regularEdges = append(regularEdges, edge)
		}
		balanceObstacles := make([]geo.Box, 0, len(existingLabelBoxes.edgeLabelBoxes())+len(containerTitles))
		balanceObstacles = append(balanceObstacles, existingLabelBoxes.edgeLabelBoxes()...)
		for i := range containerTitles {
			balanceObstacles = append(balanceObstacles, containerTitles[i].box)
		}
		if err := shortenGridTurns(g, regularEdges, balanceObstacles, false, guard); err != nil {
			return err
		}
		if err := balanceRegularEdgesGuarded(g, lockedEdges, regularEdges, balanceObstacles, guard); err != nil {
			return err
		}
		if err := applyGridShortcuts(g, ovg.gridShortcuts, guard); err != nil {
			return err
		}
		if err := separateGridLinks(g, edges, unselectedEdges, existingLabelBoxes.edgeLabelBoxes(), guard); err != nil {
			return err
		}
		// Spacing can shift one bend past the next, even on a path
		// that was monotone when it left the visibility graph.
		if err := shortenGridTurns(g, regularEdges, balanceObstacles, true, guard); err != nil {
			return err
		}
		return finishStandaloneRoutes(ctx, g, edges, ovg, guard)
	})
}

func finishStandaloneRoutes(ctx context.Context, g *layoutgraph.Graph, edges []*layoutgraph.Edge, ovg *OVG, guard *routeWorkGuard) error {
	for _, edge := range edges {
		if err := traceToShapeBorderGuarded(edge, guard); err != nil {
			return err
		}
	}
	if err := reorderDuplicatesInEdgesGuarded(edges, guard); err != nil {
		return err
	}
	if err := guard.step(); err != nil {
		return err
	}
	if err := labeling.PlaceNewEdgesWithDetour(ctx, g, edges, gridCaptionRoute(g, ovg, guard)); err != nil {
		return err
	}
	return guard.finish()
}

type containerTitleBox struct {
	owner *layoutgraph.Node
	box   geo.Box
}

func collectVisibleContainerTitleBoxes(g *layoutgraph.Graph, guard *routeWorkGuard) ([]containerTitleBox, error) {
	titles := make([]containerTitleBox, 0)
	for _, node := range g.Nodes {
		if err := guard.step(); err != nil {
			return nil, err
		}
		if node == nil || !node.IsContainer() {
			continue
		}
		if box, ok := nodeLabelObstacleBox(node); ok {
			titles = append(titles, containerTitleBox{
				owner: node,
				box:   box,
			})
		}
	}
	return titles, nil
}

func pointsContainerTitleHitCount(points []*geo.Point, edge *layoutgraph.Edge, titles []containerTitleBox, guard *routeWorkGuard) (int, error) {
	if len(points) < 2 || len(titles) == 0 {
		return 0, nil
	}
	hits := 0
	for i := 0; i+1 < len(points); i++ {
		if err := guard.step(); err != nil {
			return 0, err
		}
		if points[i] == nil || points[i+1] == nil {
			continue
		}
		for j := range titles {
			if err := guard.step(); err != nil {
				return 0, err
			}
			if edge != nil && (titles[j].owner == edge.From || titles[j].owner == edge.To) {
				continue
			}
			if segmentIntersectsBox(points[i], points[i+1], &titles[j].box) {
				hits++
			}
		}
	}
	return hits, nil
}
