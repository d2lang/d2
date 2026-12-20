package routing

// Slingshot is an optimization to attempt a rule-based routing before falling back to BFS search
// gravitational slingshot: https://en.wikipedia.org/wiki/Gravity_assist
//
// TERMINOLOGY:
// ============
//
//   - Vertical Launch:
//     In any diagonal orientation, there are two L shapes
//     A "vertical launch" is the one that starts vertically, so in the TopLeft orientation below, describes route 1
//
//   - Anchor:
//     The anchor is the OVG node used to turn/slingshot, "a" below
//
// . ┌────────┐
// . │        │     2
// . │        ├─────────┐
// . │   s    │         │
// . │        │         │
// . └───┬────┘         │
// .     │              │
// .     │              ▼
// .   1 │          ┌────────┐
// .     │          │        │
// .     │          │        │
// .     a─────────►│   t    │
// .                │        │
// .                └────────┘

import (
	"context"
	"math"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/labeling"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// launch simulates the route blasting off from source, going around the anchor, and landing on target
// It returns the distance if successful, with 0.0 meaning it crashed into a node along the way
func (scan *flightScan) launch(source, anchor, target *OVGNode) (float64, error) {
	intersects, err := scan.intersects(source.Point, anchor.Point)
	if err != nil {
		return 0, err
	}
	if intersects {
		return 0.0, nil
	}

	intersects, err = scan.intersects(target.Point, anchor.Point)
	if err != nil {
		return 0, err
	}
	if intersects {
		return 0.0, nil
	}

	d := geo.EuclideanDistance(
		source.X,
		source.Y,
		anchor.X,
		anchor.Y,
	) + geo.EuclideanDistance(
		target.X,
		target.Y,
		anchor.X,
		anchor.Y,
	)

	return d, nil
}

// An edge router tries both orientations for each connection in turn.
// Keep the temporary lists on that worker. Returned paths have their own
// storage and never refer to these slices.
type slingshotScratch struct {
	leg, candidate           []*OVGNode
	launch, land             []*OVGNode
	seen                     map[*OVGNode]struct{}
	source, target           map[*OVGNode]*OVGNode
	sourceOrder, targetOrder []*OVGNode
	byAxis                   map[float64]axisGroup
	next                     []int32
}

type axisGroup struct{ first, last int32 }

func (router *ovgEdgeRouter) facingPorts(out []*OVGNode, owner *layoutgraph.Node, direction geo.Orientation) []*OVGNode {
	out = out[:0]
	if direction == geo.NONE {
		return out
	}
	ports := router.ovg.Ports[owner]
	scratch := &router.flight
	if scratch.seen == nil || len(scratch.seen) > maxRetainedSegments {
		scratch.seen = make(map[*OVGNode]struct{}, len(ports))
	} else {
		clear(scratch.seen)
	}
	for _, port := range ports {
		if _, ok := scratch.seen[port]; ok {
			continue
		}
		scratch.seen[port] = struct{}{}
		if port.hasPortDirection(owner, direction) {
			out = append(out, port)
		}
	}
	return out
}

func (router *ovgEdgeRouter) findLaunchings(isVerticalLaunch bool, orientation geo.Orientation, gSource *layoutgraph.Node) []*OVGNode {
	direction := geo.NONE
	switch orientation {
	case geo.TopLeft:
		if isVerticalLaunch {
			direction = geo.Bottom
		} else {
			direction = geo.Right
		}
	case geo.TopRight:
		if isVerticalLaunch {
			direction = geo.Bottom
		} else {
			direction = geo.Left
		}
	case geo.BottomLeft:
		if isVerticalLaunch {
			direction = geo.Top
		} else {
			direction = geo.Right
		}
	case geo.BottomRight:
		if isVerticalLaunch {
			direction = geo.Top
		} else {
			direction = geo.Left
		}
	}
	router.flight.launch = router.facingPorts(router.flight.launch, gSource, direction)
	return router.flight.launch
}

func (router *ovgEdgeRouter) findLandings(isVerticalLaunch bool, orientation geo.Orientation, gTarget *layoutgraph.Node) []*OVGNode {
	direction := geo.NONE
	switch orientation {
	case geo.TopLeft:
		if isVerticalLaunch {
			direction = geo.Left
		} else {
			direction = geo.Top
		}
	case geo.TopRight:
		if isVerticalLaunch {
			direction = geo.Right
		} else {
			direction = geo.Top
		}
	case geo.BottomLeft:
		if isVerticalLaunch {
			direction = geo.Left
		} else {
			direction = geo.Bottom
		}
	case geo.BottomRight:
		if isVerticalLaunch {
			direction = geo.Right
		} else {
			direction = geo.Bottom
		}
	}
	router.flight.land = router.facingPorts(router.flight.land, gTarget, direction)
	return router.flight.land
}

func undershot(n *OVGNode, target *layoutgraph.Node, orientation geo.Orientation, isVerticalLaunch bool) bool {
	switch orientation {
	case geo.TopLeft:
		if isVerticalLaunch && n.Y < target.TopLeft.Y {
			return true
		} else if !isVerticalLaunch && n.X < target.TopLeft.X {
			return true
		}
	case geo.TopRight:
		if isVerticalLaunch && n.Y < target.TopLeft.Y {
			return true
		} else if !isVerticalLaunch && n.X > target.TopLeft.X+target.Width {
			return true
		}
	case geo.BottomLeft:
		if isVerticalLaunch && n.Y > target.TopLeft.Y+target.Height {
			return true
		} else if !isVerticalLaunch && n.X < target.TopLeft.X {
			return true
		}
	case geo.BottomRight:
		if isVerticalLaunch && n.Y > target.TopLeft.Y+target.Height {
			return true
		} else if !isVerticalLaunch && n.X > target.TopLeft.X+target.Width {
			return true
		}
	}
	return false
}

// overshot returns true if n is past the target, given the orientation of the source.
// E.g., if the arrow is here, there is no need to keep searching for L-shape or S-shape routes
// . ┌───┐
// . │ s │
// . └─┬─┘
// .   │
// .   │   ┌───┐
// .   │   │ t │
// .   │   └───┘
// .   ▼
//
// L routes can keep going until n is completely past t
// S routes are overshot when n reaches any part of t
func overshot(n *OVGNode, target *layoutgraph.Node, orientation geo.Orientation, isVerticalLaunch, forLRoute bool) bool {
	switch orientation {
	case geo.TopLeft:
		if isVerticalLaunch {
			if forLRoute && n.Y > target.TopLeft.Y+target.Height {
				return true
			}
			if !forLRoute && n.Y > target.TopLeft.Y {
				return true
			}
		} else {
			if forLRoute && n.X > target.TopLeft.X+target.Width {
				return true
			}
			if !forLRoute && n.X > target.TopLeft.X {
				return true
			}
		}
	case geo.TopRight:
		if isVerticalLaunch {
			if forLRoute && n.Y > target.TopLeft.Y+target.Height {
				return true
			}
			if !forLRoute && n.Y > target.TopLeft.Y {
				return true
			}
		} else {
			if forLRoute && n.X < target.TopLeft.X {
				return true
			}
			if !forLRoute && n.X < target.TopLeft.X+target.Width {
				return true
			}
		}
	case geo.BottomLeft:
		if isVerticalLaunch {
			if forLRoute && n.Y < target.TopLeft.Y {
				return true
			}
			if !forLRoute && n.Y < target.TopLeft.Y+target.Height {
				return true
			}
		} else {
			if forLRoute && n.X > target.TopLeft.X+target.Width {
				return true
			}
			if !forLRoute && n.X > target.TopLeft.X {
				return true
			}
		}
	case geo.BottomRight:
		if isVerticalLaunch {
			if forLRoute && n.Y < target.TopLeft.Y {
				return true
			}
			if !forLRoute && n.Y < target.TopLeft.Y+target.Height {
				return true
			}
		} else {
			if forLRoute && n.X < target.TopLeft.X {
				return true
			}
			if !forLRoute && n.X < target.TopLeft.X+target.Width {
				return true
			}
		}
	}
	return false
}

func isOnFlightPlan(prev, next *OVGNode, orientation geo.Orientation, isVerticalLaunch bool) bool {
	switch orientation {
	case geo.TopLeft:
		if isVerticalLaunch && next.X == prev.X && next.Y > prev.Y {
			return true
		} else if !isVerticalLaunch && next.Y == prev.Y && next.X > prev.X {
			return true
		}
	case geo.TopRight:
		if isVerticalLaunch && next.X == prev.X && next.Y > prev.Y {
			return true
		} else if !isVerticalLaunch && next.Y == prev.Y && next.X < prev.X {
			return true
		}
	case geo.BottomLeft:
		if isVerticalLaunch && next.X == prev.X && next.Y < prev.Y {
			return true
		} else if !isVerticalLaunch && next.Y == prev.Y && next.X > prev.X {
			return true
		}
	case geo.BottomRight:
		if isVerticalLaunch && next.X == prev.X && next.Y < prev.Y {
			return true
		} else if !isVerticalLaunch && next.Y == prev.Y && next.X < prev.X {
			return true
		}
	}
	return false
}

// If s and t exist in a vacuum, the choice of 1 and 2 is indistinguishable
// But consider the x's
// If s and t are connected to those x's, route 1 likely impedes on their routes, while route 2 likely won't
// So routes which are less likely to take up the routing space of other nodes are preferred
//
//	┌────────┐
//	│        │     2
//	│        ├─────────┐
//	│   s    │         │
//	│        │         │
//	└───┬────┘         │
//	    │              │
//
// x     │              ▼
//
//	   1 │          ┌────────┐
//	     │          │        │
//	x    │          │        │
//	     └─────────►│   t    │
//	                │        │
//	                └────────┘
func preferLaunchingVertically(gSource, gTarget *layoutgraph.Node, orientation geo.Orientation) (preferred bool, isStrong bool) {
	numInVerticalLaunchSpace := 0
	numInHorizontalLaunchSpace := 0

	var verticalSpaceSourceOrientations []geo.Orientation
	var verticalSpaceTargetOrientations []geo.Orientation
	var horizontalSpaceSourceOrientations []geo.Orientation
	var horizontalSpaceTargetOrientations []geo.Orientation

	switch orientation {
	case geo.TopLeft:
		verticalSpaceSourceOrientations = []geo.Orientation{geo.BottomLeft, geo.Bottom}
		verticalSpaceTargetOrientations = []geo.Orientation{geo.Left, geo.BottomLeft}
		horizontalSpaceSourceOrientations = []geo.Orientation{geo.TopRight, geo.Right}
		horizontalSpaceTargetOrientations = []geo.Orientation{geo.Top, geo.TopRight}
	case geo.TopRight:
		verticalSpaceSourceOrientations = []geo.Orientation{geo.BottomRight, geo.Bottom}
		verticalSpaceTargetOrientations = []geo.Orientation{geo.Right, geo.BottomRight}
		horizontalSpaceSourceOrientations = []geo.Orientation{geo.TopLeft, geo.Left}
		horizontalSpaceTargetOrientations = []geo.Orientation{geo.Top, geo.TopLeft}
	case geo.BottomLeft:
		verticalSpaceSourceOrientations = []geo.Orientation{geo.TopLeft, geo.Top}
		verticalSpaceTargetOrientations = []geo.Orientation{geo.Left, geo.TopLeft}
		horizontalSpaceSourceOrientations = []geo.Orientation{geo.BottomRight, geo.Right}
		horizontalSpaceTargetOrientations = []geo.Orientation{geo.Bottom, geo.BottomRight}
	case geo.BottomRight:
		verticalSpaceSourceOrientations = []geo.Orientation{geo.TopRight, geo.Top}
		verticalSpaceTargetOrientations = []geo.Orientation{geo.Right, geo.TopRight}
		horizontalSpaceSourceOrientations = []geo.Orientation{geo.BottomLeft, geo.Left}
		horizontalSpaceTargetOrientations = []geo.Orientation{geo.Bottom, geo.BottomLeft}
	}

	for _, e := range gSource.Edges {
		adj := gSource.Adjacent(e)
		if adj == gTarget {
			continue
		}
		o := adj.Orientation(gSource)
		if o == geo.NONE {
			continue
		}
		if slices.Contains(verticalSpaceSourceOrientations, o) {
			numInVerticalLaunchSpace++
		}
		if slices.Contains(horizontalSpaceSourceOrientations, o) {
			numInHorizontalLaunchSpace++
		}
	}

	for _, e := range gTarget.Edges {
		adj := gTarget.Adjacent(e)
		if adj == gSource {
			continue
		}
		o := adj.Orientation(gTarget)
		if o == geo.NONE {
			continue
		}
		if slices.Contains(verticalSpaceTargetOrientations, o) {
			numInVerticalLaunchSpace++
		} else if slices.Contains(horizontalSpaceTargetOrientations, o) {
			numInHorizontalLaunchSpace++
		}
	}

	// Even if there is no distinction, we don't just want to always prefer one or the other, as that can lead to weird looking graphs
	// So we use node ID as a pseudo-random tiebreak
	if numInVerticalLaunchSpace == numInHorizontalLaunchSpace {
		return gSource.ID < gTarget.ID, false
	}
	return numInVerticalLaunchSpace < numInHorizontalLaunchSpace, true
}

// fillPathGuarded returns a borrowed leg, valid until the next call on this router.
func (router *ovgEdgeRouter) fillPathGuarded(from, to *OVGNode) (filled []*OVGNode, success bool, err error) {
	out := append(router.flight.leg[:0], from)
	curr := from
	for {
		if err := router.work.step(); err != nil {
			return nil, false, err
		}
		prev := curr
		for _, edge := range curr.Edges {
			if err := router.work.step(); err != nil {
				return nil, false, err
			}
			adjacent := curr.Adjacent(edge)
			onPath := false
			if from.X == to.X && adjacent.X == curr.X {
				onPath = from.Y < to.Y && curr.Y < adjacent.Y || from.Y > to.Y && curr.Y > adjacent.Y
			} else if from.Y == to.Y && adjacent.Y == curr.Y {
				onPath = from.X < to.X && curr.X < adjacent.X || from.X > to.X && curr.X > adjacent.X
			}
			if onPath {
				curr = adjacent
				break
			}
		}
		if curr == prev {
			return nil, false, nil
		}
		if curr == to {
			break
		}
		out = append(out, curr)
	}
	router.flight.leg = out
	return out, true, nil
}

// Avoid clearing one unusually long route's storage on every later edge.
const maxRetainedSegments = 4096

type RouteChecker struct {
	mem     map[directedOVGSegment]bool
	compute func(from, to *OVGNode) (bool, error)
}

func (router *ovgEdgeRouter) newFallibleRouteChecker(compute func(from, to *OVGNode) (bool, error)) *RouteChecker {
	if router.segmentSharing == nil || len(router.segmentSharing) > maxRetainedSegments {
		router.segmentSharing = make(map[directedOVGSegment]bool)
	} else {
		clear(router.segmentSharing)
	}
	return &RouteChecker{
		mem:     router.segmentSharing,
		compute: compute,
	}
}

func (checker RouteChecker) check(from, to *OVGNode) (bool, error) {
	segment := directedOVGSegment{from, to}
	if shared, ok := checker.mem[segment]; ok {
		return shared, nil
	}
	shared, err := checker.compute(from, to)
	checker.mem[segment] = shared
	if err != nil {
		return false, err
	}
	return shared, nil
}

type routeCrossingCounter struct {
	mem     map[directedOVGSegment]int
	compute func(from, to *OVGNode) (int, error)
}

func (router *ovgEdgeRouter) newRouteCrossingCounter(compute func(from, to *OVGNode) (int, error)) *routeCrossingCounter {
	if router.segmentCrossings == nil || len(router.segmentCrossings) > maxRetainedSegments {
		router.segmentCrossings = make(map[directedOVGSegment]int)
	} else {
		clear(router.segmentCrossings)
	}
	return &routeCrossingCounter{
		mem:     router.segmentCrossings,
		compute: compute,
	}
}

func (counter *routeCrossingCounter) count(from, to *OVGNode) (int, error) {
	segment := directedOVGSegment{from, to}
	if c, ok := counter.mem[segment]; ok {
		return c, nil
	}
	c, err := counter.compute(from, to)
	if err != nil {
		return 0, err
	}
	counter.mem[segment] = c
	return c, nil
}

// countPathCrossings counts actual unshareable crossings along a constructed
// OVG slingshot path [source, sPort, ..., tPort, target] using the same
// disjoint Case 1 (occupied interior OVG vertices) + Case 2 (mid-span crossing
// index) model as Dijkstra search. Shareable fan trunks therefore count as 0,
// while both OVG-split and unsplit crossing wires count exactly once each.
func (router *ovgEdgeRouter) countPathCrossings(gEdge *layoutgraph.Edge, path []*OVGNode) (int, error) {
	crossings := 0
	var occupied []*layoutgraph.Edge
	for i := 1; i < len(path)-2; i++ {
		if err := router.work.step(); err != nil {
			return 0, err
		}
		u, v := path[i], path[i+1]
		if i > 1 {
			routes := router.routesAtNode(u)
			if len(routes) > 0 {
				occupied = occupied[:0]
				mixedFan := false
				for _, r := range routes {
					if err := router.work.step(); err != nil {
						return 0, err
					}
					if !r.GEdge.IsInvisible {
						mixedFan = mixedFan || mixesDirectedFans(gEdge, occupied, r.GEdge)
						occupied = append(occupied, r.GEdge)
					}
				}
				if len(occupied) > 0 {
					allShareable, err := edgeCanOverlapEdgesGuarded(gEdge, occupied, nil, nil, router.work)
					if err != nil {
						return 0, err
					}
					if mixedFan && allShareable && path[i-1].X != v.X && path[i-1].Y != v.Y {
						crossings++
					}
					if !allShareable {
						if len(occupied) == 1 {
							crossings++
						} else {
							unshareable := 0
							for idx := range occupied {
								shareable, err := edgeCanOverlapEdgesGuarded(gEdge, occupied[idx:idx+1], nil, nil, router.work)
								if err != nil {
									return 0, err
								}
								if !shareable {
									unshareable++
								}
							}
							if unshareable == 0 {
								unshareable = 1
							}
							crossings += unshareable
						}
					}
				}
			}
		}
		for _, e := range u.Edges {
			if err := router.work.step(); err != nil {
				return 0, err
			}
			if u.Adjacent(e) == v {
				crossings += router.crossings.crossingsFor(e)
				break
			}
		}
	}
	return crossings, nil
}

func (router *ovgEdgeRouter) arrowheadLabelOverlapPenalty(gEdge *layoutgraph.Edge, route []*OVGNode) (penalty float64, err error) {
	if gEdge.SourceArrowheadLabel == nil && gEdge.TargetArrowheadLabel == nil {
		return 0, nil
	}

	routePoints := make([]*geo.Point, 0, len(route)-2)
	for i := 1; i < len(route)-1; i++ {
		if err := router.work.step(); err != nil {
			return 0, err
		}
		routePoints = append(routePoints, route[i].Point)
	}

	nonAncestors, err := filterEdgeAncestorsGuarded(gEdge, router.graph.Nodes, router.work)
	if err != nil {
		return 0, err
	}

	if l := gEdge.SourceArrowheadLabel; l != nil {
		pal := labeling.PositionArrowheadLabel(gEdge, false, routePoints)
		cost, err := positionedArrowheadLabelCostGuarded(*pal, nonAncestors, router.positionedLabels, router.routes, nil, router.work)
		if err != nil {
			return 0, err
		}
		penalty += cost
	}
	if l := gEdge.TargetArrowheadLabel; l != nil {
		pal := labeling.PositionArrowheadLabel(gEdge, true, routePoints)
		cost, err := positionedArrowheadLabelCostGuarded(*pal, nonAncestors, router.positionedLabels, router.routes, nil, router.work)
		if err != nil {
			return 0, err
		}
		penalty += cost
	}
	return penalty, nil
}

func (router *ovgEdgeRouter) slingshot(ctx context.Context, gEdge *layoutgraph.Edge) ([]*OVGNode, float64, error) {
	if err := router.bindWork(ctx); err != nil {
		return nil, 0, err
	}
	if err := router.work.step(); err != nil {
		return nil, 0, err
	}
	gSource := gEdge.From
	gTarget := gEdge.To

	if gSource.Cluster != nil || gTarget.Cluster != nil {
		return nil, 0.0, nil
	}

	orientation := gSource.Orientation(gTarget)
	if orientation == geo.NONE {
		// nolint: nilerr
		return nil, 0.0, nil
	}
	if gEdge.HasTableColumn() {
		return nil, 0.0, nil
	}
	if !orientation.IsDiagonal() {
		return nil, 0.0, nil
	}

	// A single slingshot probes many segments serially. Reuse its short overlap buffer.
	var overlapBuf [4]OVGEdge
	occupiedRouteChecker := router.newFallibleRouteChecker(func(from, to *OVGNode) (bool, error) {
		var overlappingEdges []*layoutgraph.Edge
		overlappingRoutes, err := router.findOverlappingRoutes(from, to, overlapBuf[:0])
		if err != nil {
			return false, err
		}
		for _, route := range overlappingRoutes {
			if err := router.work.step(); err != nil {
				return false, err
			}
			overlappingEdges = append(overlappingEdges, route.GEdge)
			if gEdge.IsDirected() && route.GEdge.IsDirected() {
				opposing, err := router.hasOpposingSegment(route, from, to)
				if err != nil || opposing {
					return opposing, err
				}
			}
		}
		canOverlap, err := edgeCanOverlapEdgesGuarded(gEdge, overlappingEdges, nil, nil, router.work)
		if err != nil {
			return false, err
		}
		return len(overlappingEdges) > 0 && !canOverlap, nil
	})

	crossedRouteCounter := router.newRouteCrossingCounter(func(from, to *OVGNode) (int, error) {
		return router.edgeSet.countIntersectionsUpToGuarded(NewOVGEdge(from, to), router.work, 8)
	})

	var shortestPath []*OVGNode
	shortestFlight := math.Inf(1)
	bestCrossings := 0

	order := []bool{false, true}
	if err := router.work.reserveSum(uint64(len(gSource.Edges)), uint64(len(gTarget.Edges))); err != nil {
		return nil, 0, err
	}
	verticalPref, strongLaunchPref := preferLaunchingVertically(gSource, gTarget, orientation)
	if verticalPref {
		order = []bool{true, false}
	}

	if !gEdge.IsBetweenTableColumns() {
		// as we route column to column, there's no way to get L shaped routes between tables
		lPath, lFlight, err := router.findLShapedRoute(
			ctx,
			router.routes,
			order,
			verticalPref,
			strongLaunchPref,
			gEdge,
			orientation,
			occupiedRouteChecker,
			crossedRouteCounter,
		)
		if err != nil {
			return nil, 0, err
		}
		if lFlight != math.Inf(1) {
			lFlight += router.turnCost
			if router.work.used >= router.work.limit/8 {
				return lPath, lFlight, nil
			}
			lCrossings, err := router.countPathCrossings(gEdge, lPath)
			if err != nil {
				return nil, 0, err
			}
			if lCrossings == 0 {
				return lPath, lFlight, nil
			}
			shortestPath = lPath
			shortestFlight = lFlight
			bestCrossings = lCrossings
		}
	}

	sPath, sFlight, err := router.findSShapedRoute(
		ctx,
		order,
		verticalPref,
		strongLaunchPref,
		gEdge,
		orientation,
		occupiedRouteChecker,
		crossedRouteCounter,
	)
	if err != nil {
		return nil, 0, err
	}
	if sPath != nil && sFlight < shortestFlight {
		sCrossings := bestCrossings
		if router.work.used < router.work.limit/8 {
			sCrossings, err = router.countPathCrossings(gEdge, sPath)
			if err != nil {
				return nil, 0, err
			}
		}
		// Only replace an existing 1-bend L-shape with a 2-bend S-shape if it
		// strictly reduces real unshareable crossings.
		if shortestPath == nil || sCrossings < bestCrossings {
			shortestPath = sPath
			shortestFlight = sFlight
			bestCrossings = sCrossings
		}
	}
	// When even the best L- or S-shaped slingshot route crosses >= 3 existing
	// wires (crossing penalty >= 4.5*turnCost, exceeding a 4-bend detour), defer
	// to full OVG Dijkstra search while work headroom remains. Keep adjacent-rank
	// same-hierarchy edges in their inter-rank corridor so downstream hierarchy
	// corridor refinement can stagger them rather than wrapping behind a rank.
	adjacentHierarchyRank := gSource.Hierarchy != nil && gSource.Hierarchy == gTarget.Hierarchy &&
		math.Abs(float64(gSource.HierarchyLevel()-gTarget.HierarchyLevel())) == 1
	if !adjacentHierarchyRank && bestCrossings >= 3 && router.work.used < router.work.limit/8 {
		return nil, 0, nil
	}
	return shortestPath, shortestFlight, nil
}

func (router *ovgEdgeRouter) findLShapedRoute(
	ctx context.Context,
	routes []*Route,
	order []bool,
	verticalPref bool,
	strongLaunchPref bool,
	gEdge *layoutgraph.Edge,
	orientation geo.Orientation,
	occupiedRouteChecker *RouteChecker,
	crossedRouteCounter *routeCrossingCounter,
) ([]*OVGNode, float64, error) {
	if err := router.bindWork(ctx); err != nil {
		return nil, 0, err
	}
	if err := router.work.step(); err != nil {
		return nil, 0, err
	}
	gSource := gEdge.From
	gTarget := gEdge.To

	source := router.ovg.Centers[gSource]
	target := router.ovg.Centers[gTarget]

	var shortestPath []*OVGNode
	shortestFlight := math.Inf(1)
	bestLaunchScore := math.Inf(1)

	scan := router.flightScan(gEdge)
	crossingPenalty := router.slingshotCrossingPenalty(gSource, gTarget)

	for _, isVerticalLaunch := range order {
		if err := router.work.step(); err != nil {
			return nil, 0, err
		}
		if isVerticalLaunch && gEdge.FromTableColumnIndex != nil {
			// this can't happen
			continue
		}
		var axisBestPath []*OVGNode
		axisBestFlight := math.Inf(1)
		axisBestLaunchScore := math.Inf(1)
		var sourcePorts, targetPorts []*OVGNode
		if gEdge.FromTableColumnIndex == nil {
			if err := router.work.add(uint64(len(router.ovg.Ports[gSource]))); err != nil {
				return nil, 0, err
			}
			sourcePorts = router.findLaunchings(isVerticalLaunch, orientation, gSource)
		}
		if gEdge.ToTableColumnIndex == nil {
			if err := router.work.add(uint64(len(router.ovg.Ports[gTarget]))); err != nil {
				return nil, 0, err
			}
			targetPorts = router.findLandings(isVerticalLaunch, orientation, gTarget)
		}
		if gEdge.HasTableColumn() {
			sPorts, tPorts, err := router.tablePorts(gEdge, gSource, gTarget, true)
			if err != nil {
				return nil, 0, err
			}
			for port := range sPorts {
				sourcePorts = append(sourcePorts, port)
			}
			for port := range tPorts {
				targetPorts = append(targetPorts, port)
			}
		}

		for _, sPort := range sourcePorts {
			if err := router.work.step(); err != nil {
				return nil, 0, err
			}
			curr := sPort
			for {
				if err := router.work.step(); err != nil {
					return nil, 0, err
				}
				var next *OVGNode
				for _, e := range curr.Edges {
					if err := router.work.step(); err != nil {
						return nil, 0, err
					}
					adj := curr.Adjacent(e)

					if isOnFlightPlan(curr, adj, orientation, isVerticalLaunch) {
						next = adj
						break
					}
				}
				if next == nil || overshot(next, gTarget, orientation, isVerticalLaunch, true) {
					break
				}
				occupied, err := occupiedRouteChecker.check(curr, next)
				if err != nil {
					return nil, 0, err
				}
				if occupied {
					break
				}
				curr = next
				if undershot(next, gTarget, orientation, isVerticalLaunch) {
					continue
				}
				for _, tPort := range targetPorts {
					if err := router.work.step(); err != nil {
						return nil, 0, err
					}
					if isVerticalLaunch && next.Y != tPort.Y {
						continue
					}
					if !isVerticalLaunch && next.X != tPort.X {
						continue
					}

					if crampedGridArrow(gEdge, sPort, next, next, tPort) {
						continue
					}
					d, err := scan.launch(sPort, next, tPort)
					if err != nil {
						return nil, 0, err
					}
					if d == 0.0 {
						continue
					}

					cross1, err := crossedRouteCounter.count(sPort, next)
					if err != nil {
						return nil, 0, err
					}
					cross2, err := crossedRouteCounter.count(next, tPort)
					if err != nil {
						return nil, 0, err
					}
					if totalCrossings := cross1 + cross2; totalCrossings > 0 {
						d += float64(totalCrossings) * crossingPenalty
					}

					if strongLaunchPref {
						launchPenalty := router.graph.CrossingCost() / 2.0
						if verticalPref && !isVerticalLaunch {
							d += launchPenalty
						}
						if !verticalPref && isVerticalLaunch {
							d += launchPenalty
						}
					}
					sPenalty := router.slingshotNonCenterPortPenalty(sPort, gSource, gEdge)
					tPenalty := router.slingshotNonCenterPortPenalty(tPort, gTarget, gEdge)
					d += sPenalty + tPenalty
					if d < axisBestFlight {
						path := append(router.flight.candidate[:0], source)
						p, ok, err := router.fillPathGuarded(sPort, next)
						if err != nil {
							return nil, 0, err
						}
						if !ok {
							continue
						}
						path = append(path, p...)
						p, ok, err = router.fillPathGuarded(next, tPort)
						if err != nil {
							return nil, 0, err
						}
						if !ok {
							continue
						}
						p = append(p, tPort)
						// We already checked share for sPort to anchor
						badShare := false
						for i := 0; i < len(p)-1; i++ {
							if err := router.work.step(); err != nil {
								return nil, 0, err
							}
							curr, next := p[i], p[i+1]
							occupied, err := occupiedRouteChecker.check(curr, next)
							if err != nil {
								return nil, 0, err
							}
							if occupied {
								badShare = true
								break
							}
						}
						if badShare {
							continue
						}
						path = append(path, p...)
						path = append(path, target)
						router.flight.candidate = path

						// even if it is ok to share with a route, we don't want the exact same route
						duplicateRoute := false
						for _, r := range routes {
							if err := router.work.step(); err != nil {
								return nil, 0, err
							}
							if nonNilEquals(&r.FromPort, sPort.Point) && nonNilEquals(&r.ToPort, tPort.Point) && len(r.OVGNodes) == len(path) {
								isDuplicate := true
								// check if points between ports are equal
								for i := 2; i < len(path)-2; i++ {
									if err := router.work.step(); err != nil {
										return nil, 0, err
									}
									if !nonNilEquals(r.OVGNodes[i].Point, path[i].Point) {
										isDuplicate = false
										break
									}
								}
								if isDuplicate {
									duplicateRoute = true
									break
								}
							}
						}
						if duplicateRoute {
							continue
						}

						labelPenalty, err := router.arrowheadLabelOverlapPenalty(gEdge, path)
						if err != nil {
							return nil, 0, err
						}
						containerLabelPenalty, err := router.placedContainerLabelPenalty(gEdge, path)
						if err != nil {
							return nil, 0, err
						}
						d += labelPenalty + containerLabelPenalty
						if d < axisBestFlight {
							axisBestFlight = d
							axisBestPath = append(axisBestPath[:0], path...)
							contestedOffset := 0.0
							if sPenalty == 0 && !sPort.isCenterPortOf(gSource) {
								contestedOffset += portOffsetFromFaceCenter(sPort, gSource)
							}
							if tPenalty == 0 && !tPort.isCenterPortOf(gTarget) {
								contestedOffset += portOffsetFromFaceCenter(tPort, gTarget)
							}
							axisBestLaunchScore = d + contestedOffset
						}
					}
				}
			}
		}
		if axisBestPath != nil && axisBestLaunchScore < bestLaunchScore {
			bestLaunchScore = axisBestLaunchScore
			shortestFlight = axisBestFlight
			shortestPath = axisBestPath
		}
	}

	return shortestPath, shortestFlight, nil
}

func (router *ovgEdgeRouter) findSShapedRoute(
	ctx context.Context,
	order []bool,
	verticalPref bool,
	strongLaunchPref bool,
	gEdge *layoutgraph.Edge,
	orientation geo.Orientation,
	occupiedRouteChecker *RouteChecker,
	crossedRouteCounter *routeCrossingCounter,
) ([]*OVGNode, float64, error) {
	if err := router.bindWork(ctx); err != nil {
		return nil, 0, err
	}
	if err := router.work.step(); err != nil {
		return nil, 0, err
	}
	gSource := gEdge.From
	gTarget := gEdge.To

	source := router.ovg.Centers[gSource]
	target := router.ovg.Centers[gTarget]

	var shortestPath []*OVGNode
	shortestFlight := math.Inf(1)
	bestLaunchScore := math.Inf(1)

	scan := router.flightScan(gEdge)
	crossingPenalty := router.slingshotCrossingPenalty(gSource, gTarget)

	for _, isVerticalLaunch := range order {
		if err := router.work.step(); err != nil {
			return nil, 0, err
		}
		var sourcePorts, targetPorts []*OVGNode
		if isVerticalLaunch && gEdge.FromTableColumnIndex != nil {
			// this can't happen
			continue
		}
		var axisBestPath []*OVGNode
		axisBestFlight := math.Inf(1)
		axisBestLaunchScore := math.Inf(1)
		if gEdge.FromTableColumnIndex == nil {
			if err := router.work.add(uint64(len(router.ovg.Ports[gSource]))); err != nil {
				return nil, 0, err
			}
			sourcePorts = router.findLaunchings(isVerticalLaunch, orientation, gSource)
		}
		if gEdge.ToTableColumnIndex == nil {
			if err := router.work.add(uint64(len(router.ovg.Ports[gTarget]))); err != nil {
				return nil, 0, err
			}
			targetPorts = router.findLandings(!isVerticalLaunch, orientation, gTarget)
		}
		if gEdge.HasTableColumn() {
			sPorts, tPorts, err := router.tablePorts(gEdge, gSource, gTarget, true)
			if err != nil {
				return nil, 0, err
			}
			for port := range sPorts {
				sourcePorts = append(sourcePorts, port)
			}
			for port := range tPorts {
				targetPorts = append(targetPorts, port)
			}
		}

		scratch := &router.flight
		if scratch.source == nil || max(len(scratch.source), len(scratch.target)) > maxRetainedSegments {
			scratch.source = make(map[*OVGNode]*OVGNode)
			scratch.target = make(map[*OVGNode]*OVGNode)
			scratch.byAxis = make(map[float64]axisGroup)
		} else {
			clear(scratch.source)
			clear(scratch.target)
			clear(scratch.byAxis)
		}
		sourceAnchors, targetAnchors := scratch.source, scratch.target
		sAnchorOrder, tAnchorOrder := scratch.sourceOrder[:0], scratch.targetOrder[:0]

		for _, sPort := range sourcePorts {
			if err := router.work.step(); err != nil {
				return nil, 0, err
			}
			curr := sPort
			for {
				if err := router.work.step(); err != nil {
					return nil, 0, err
				}
				var next *OVGNode
				for _, e := range curr.Edges {
					if err := router.work.step(); err != nil {
						return nil, 0, err
					}
					adj := curr.Adjacent(e)

					if isOnFlightPlan(curr, adj, orientation, isVerticalLaunch) {
						next = adj
						break
					}
				}
				if next == nil {
					break
				}
				if overshot(next, gTarget, orientation, isVerticalLaunch, false) {
					break
				}
				occupied, err := occupiedRouteChecker.check(curr, next)
				if err != nil {
					return nil, 0, err
				}
				if occupied {
					break
				}

				sourceAnchors[next] = sPort
				sAnchorOrder = append(sAnchorOrder, next)
				curr = next
			}
		}

		for _, tPort := range targetPorts {
			if err := router.work.step(); err != nil {
				return nil, 0, err
			}
			curr := tPort
			for {
				if err := router.work.step(); err != nil {
					return nil, 0, err
				}
				var next *OVGNode
				for _, e := range curr.Edges {
					if err := router.work.step(); err != nil {
						return nil, 0, err
					}
					adj := curr.Adjacent(e)

					if isOnFlightPlan(curr, adj, orientation.GetOpposite(), isVerticalLaunch) {
						next = adj
						break
					}
				}
				if next == nil {
					break
				}
				if overshot(next, gSource, orientation.GetOpposite(), isVerticalLaunch, false) {
					break
				}
				occupied, err := occupiedRouteChecker.check(next, curr)
				if err != nil {
					return nil, 0, err
				}
				if occupied {
					break
				}

				targetAnchors[next] = tPort
				tAnchorOrder = append(tAnchorOrder, next)
				curr = next
			}
		}

		scratch.sourceOrder, scratch.targetOrder = sAnchorOrder, tAnchorOrder
		idealTurnAxes := idealTurnAxes(gSource, gTarget)
		// Prefer anchors closer to the midpoint
		if err := router.work.reserveSort(len(sAnchorOrder)); err != nil {
			return nil, 0, err
		}
		xsort.StableFunc(sAnchorOrder, func(a, b *OVGNode) int {
			var aDistance, bDistance float64
			if isVerticalLaunch {
				aDistance = math.Abs(a.Y - idealTurnAxes[1].val)
				bDistance = math.Abs(b.Y - idealTurnAxes[1].val)
			} else {
				aDistance = math.Abs(a.X - idealTurnAxes[0].val)
				bDistance = math.Abs(b.X - idealTurnAxes[0].val)
			}
			switch {
			case aDistance < bDistance:
				return -1
			case bDistance < aDistance:
				return 1
			default:
				return 0
			}
		})

		// Only aligned anchors can form the middle segment. Keep the target
		// order on each line so equal-cost routes get the same tie break.
		targetByAxis := scratch.byAxis
		scratch.next = slices.Grow(scratch.next[:0], len(tAnchorOrder))[:len(tAnchorOrder)]
		targetNext := scratch.next
		for idx, n := range tAnchorOrder {
			if err := router.work.step(); err != nil {
				return nil, 0, err
			}
			targetNext[idx] = -1
			var axis float64
			if isVerticalLaunch {
				axis = n.Y
			} else {
				axis = n.X
			}
			if grp, ok := targetByAxis[axis]; ok {
				targetNext[grp.last] = int32(idx)
				grp.last = int32(idx)
				targetByAxis[axis] = grp
			} else {
				targetByAxis[axis] = axisGroup{first: int32(idx), last: int32(idx)}
			}
		}
		for _, sAnchor := range sAnchorOrder {
			if err := router.work.step(); err != nil {
				return nil, 0, err
			}
			sPort := sourceAnchors[sAnchor]
			var sAxis float64
			if isVerticalLaunch {
				sAxis = sAnchor.Y
			} else {
				sAxis = sAnchor.X
			}
			grp, ok := targetByAxis[sAxis]
			if !ok {
				continue
			}
			for tIdx := grp.first; tIdx >= 0; tIdx = targetNext[tIdx] {
				if err := router.work.step(); err != nil {
					return nil, 0, err
				}
				tAnchor := tAnchorOrder[tIdx]
				tPort := targetAnchors[tAnchor]
				if crampedGridArrow(gEdge, sPort, sAnchor, tAnchor, tPort) {
					continue
				}
				d := 0.0
				pairs := [3][2]*OVGNode{
					{sPort, sAnchor},
					{sAnchor, tAnchor},
					{tAnchor, tPort},
				}
				intersects := false
				for i := range pairs {
					if err := router.work.step(); err != nil {
						return nil, 0, err
					}
					p0, p1 := pairs[i][0], pairs[i][1]
					intersectsNode, err := scan.intersects(p0.Point, p1.Point)
					if err != nil {
						return nil, 0, err
					}
					if intersectsNode {
						intersects = true
						break
					}
					d += geo.EuclideanDistance(p0.X, p0.Y, p1.X, p1.Y)
					crossCount, err := crossedRouteCounter.count(p0, p1)
					if err != nil {
						return nil, 0, err
					}
					if crossCount > 0 {
						d += float64(crossCount) * crossingPenalty
					}
				}
				if intersects {
					continue
				}
				if strongLaunchPref {
					launchPenalty := router.graph.CrossingCost() / 2.0
					if verticalPref && !isVerticalLaunch {
						d += launchPenalty
					}
					if !verticalPref && isVerticalLaunch {
						d += launchPenalty
					}
				}
				sPenalty := router.slingshotNonCenterPortPenalty(sPort, gSource, gEdge)
				tPenalty := router.slingshotNonCenterPortPenalty(tPort, gTarget, gEdge)
				d += sPenalty + tPenalty
				if d < axisBestFlight {
					path := append(router.flight.candidate[:0], source)
					p, ok, err := router.fillPathGuarded(sPort, sAnchor)
					if err != nil {
						return nil, 0, err
					}
					if !ok {
						continue
					}
					path = append(path, p...)
					p, ok, err = router.fillPathGuarded(sAnchor, tAnchor)
					if err != nil {
						return nil, 0, err
					}
					if !ok {
						continue
					}
					// add this just for the share check
					p = append(p, tAnchor)
					// We already checked share for sPort to sAnchor and tPort to tAnchor
					badShare := false
					for i := 0; i < len(p)-1; i++ {
						if err := router.work.step(); err != nil {
							return nil, 0, err
						}
						curr, next := p[i], p[i+1]
						occupied, err := occupiedRouteChecker.check(curr, next)
						if err != nil {
							return nil, 0, err
						}
						if occupied {
							badShare = true
							break
						}
					}
					if badShare {
						continue
					}
					path = append(path, p[:len(p)-1]...)
					p, ok, err = router.fillPathGuarded(tAnchor, tPort)
					if err != nil {
						return nil, 0, err
					}
					if !ok {
						continue
					}
					path = append(path, p...)
					path = append(path, tPort)
					path = append(path, target)
					router.flight.candidate = path

					labelPenalty, err := router.arrowheadLabelOverlapPenalty(gEdge, path)
					if err != nil {
						return nil, 0, err
					}
					containerLabelPenalty, err := router.placedContainerLabelPenalty(gEdge, path)
					if err != nil {
						return nil, 0, err
					}
					d += labelPenalty + containerLabelPenalty
					if d < axisBestFlight {
						axisBestFlight = d
						axisBestPath = append(axisBestPath[:0], path...)
						contestedOffset := 0.0
						if sPenalty == 0 && !sPort.isCenterPortOf(gSource) {
							contestedOffset += portOffsetFromFaceCenter(sPort, gSource)
						}
						if tPenalty == 0 && !tPort.isCenterPortOf(gTarget) {
							contestedOffset += portOffsetFromFaceCenter(tPort, gTarget)
						}
						axisBestLaunchScore = d + contestedOffset
					}
				}
			}
		}
		if axisBestPath != nil && axisBestLaunchScore < bestLaunchScore {
			bestLaunchScore = axisBestLaunchScore
			shortestFlight = axisBestFlight
			shortestPath = axisBestPath
		}
	}

	if shortestFlight != math.Inf(1) {
		shortestFlight += router.turnCost * 2
	}

	return shortestPath, shortestFlight, nil
}

func (router *ovgEdgeRouter) containerInsideTitleHitCost(box geo.Box) float64 {
	return router.turnCost*2 + box.Width + box.Height + 200.0
}

// placedContainerLabelPenalty penalizes slingshot paths that slice across an
// already-positioned visible container title (such as a pre-laid-out grid
// container's INSIDE_TOP_CENTER header), preferring equivalent clear launches.
func (router *ovgEdgeRouter) placedContainerLabelPenalty(gEdge *layoutgraph.Edge, path []*OVGNode) (float64, error) {
	if gEdge == nil || len(path) < 4 {
		return 0, nil
	}
	checked := make(map[*layoutgraph.Node]struct{}, 4)
	penalty := 0.0
	for _, end := range []*layoutgraph.Node{gEdge.From, gEdge.To} {
		if end == nil {
			continue
		}
		for anc := end.Container; anc != nil; anc = anc.Container {
			if err := router.work.step(); err != nil {
				return 0, err
			}
			if _, seen := checked[anc]; seen {
				break
			}
			checked[anc] = struct{}{}
			if anc.IsInvisible || anc.TopLeft == nil || anc.Shape == nil || anc.Label == nil || anc.Label.Text == "" || anc.Label.Position == label.Unset || (!anc.Label.PositionFixed() && !router.considerNodeLabels) || anc.Label.Width <= 0 || anc.Label.Height <= 0 {
				continue
			}
			tl := anc.LabelTopLeft(anc.Label.Position, anc.Label.Width, anc.Label.Height)
			if tl == nil {
				continue
			}
			box := geo.Box{TopLeft: tl, Width: anc.Label.Width, Height: anc.Label.Height}
			for i := 1; i+1 < len(path)-1; i++ {
				if err := router.work.step(); err != nil {
					return 0, err
				}
				if path[i] != nil && path[i+1] != nil && segmentIntersectsBox(path[i].Point, path[i+1].Point, &box) {
					if !anc.Label.Position.IsOutside() && !anc.Label.Position.IsBorder() {
						penalty += router.containerInsideTitleHitCost(box)
					} else {
						penalty += router.turnCost
					}
					break
				}
			}
		}
	}
	return penalty, nil
}

// Let the general search choose the approach if an L or S shortcut
// leaves no room to round the corner before the marker.
func crampedGridArrow(e *layoutgraph.Edge, source, first, last, target *OVGNode) bool {
	return e.From.GridCell && e.HasSourceArrow() && math.Abs(source.X-first.X)+math.Abs(source.Y-first.Y) < fanMarkerPitch ||
		e.To.GridCell && e.HasTargetArrow() && math.Abs(target.X-last.X)+math.Abs(target.Y-last.Y) < fanMarkerPitch
}
