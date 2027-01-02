package routing

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/invariant"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/labeling"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/nodeshape"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/typedpool"

	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
)

// Map pools for reducing allocations in hot paths
var portMapPool = typedpool.New(func() map[geo.Point]bool {
	return make(map[geo.Point]bool, 16)
})

// borrowPortMap gets a map from the pool and clears it
func borrowPortMap() map[geo.Point]bool {
	m := portMapPool.Get()
	clear(m)
	return m
}

// returnPortMap returns a map to the pool
func returnPortMap(m map[geo.Point]bool) {
	// Don't return oversized maps to pool to prevent memory leaks
	if len(m) < 128 {
		portMapPool.Put(m)
	}
}

/*
	Keeps the state for OVG edge search with data structure to quickly check if a given

edge is already in some route or if it intersects with other routes.
*/
type ovgEdgeRouter struct {
	// A worker routes one edge at a time. Reuse the maps across slingshots,
	// clearing both before testing the next edge against the updated routes.
	flight           slingshotScratch
	segmentSharing   map[directedOVGSegment]bool
	segmentCrossings map[directedOVGSegment]int

	bound            *flavorBound
	flavor           RouteGenerationFlavor
	graph            *layoutgraph.Graph
	ovg              *OVG
	edges            []*layoutgraph.Edge
	routes           []*Route
	lineEdges        []*layoutgraph.Edge // Read-only copies of the routes used by straight-line searches.
	positionedLabels []labeling.PositionedArrowheadLabel
	// Routes through each point: by point class (classSlot holds 1+ the
	// index into classRoutes, 0 for none) for points of OVG nodes, else in
	// pointToRoute. See route_search_index.go.
	classes           *ovgPointClasses
	classSlot         []int32
	classRoutes       [][]*Route
	pointToRoute      map[geo.Point][]*Route
	edgeFlags         []uint8
	turnCost          float64
	crossingCost      float64
	nonCenterPortCost float64
	edgeSet           *ovgEdgeSet
	crossings         *ovgCrossingIndex
	hasNearbyEdge     map[*OVGEdge]struct{}
	overlapSlot       []int32
	overlapRoutes     [][]*Route
	overlappingRoutes map[*OVGEdge][]*Route
	fixedOverlaps     map[*layoutgraph.Node]struct{}
	fixedOverlapsSet  bool
	// Flat 32B pointer-free search state + L1-resident touched bitset indexed
	// by OVGNode.Index, carved from scratch (see route_search_scratch.go).
	states          []searchNodeState
	touchedBits     []uint64
	touchedCount    int
	routeDirections map[*Route]routeDirectionIndex
	scratch         *routeSearchScratch
	// Usually, edge routing occurs before label placement. When the router is used
	// independently, labels are already placed and the edges should move out of the way.
	considerNodeLabels bool
	labelBoxes         *routeLabelBoxes
	activeNestedTurn   directedNestedTurn
	work               *routeSearchWorkGuard
}

func checkEdgeRoutingCanceled(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("EdgeRouting: %w", err)
	}
	return nil
}

func isContextTermination(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

type searchNodeContext struct {
	verticalDistance, horizontalDistance float64
	verticalEntry, horizontalEntry       *priorityQueueEntry
}

func (router *ovgEdgeRouter) ensureLabelBoxes(includeLabels bool) (*routeLabelBoxes, error) {
	if router.labelBoxes != nil && router.labelBoxes.includesLabels == includeLabels {
		return router.labelBoxes, nil
	}
	var existingEdges []*layoutgraph.Edge
	if includeLabels {
		selected := make(map[*layoutgraph.Edge]struct{}, len(router.edges))
		for _, e := range router.edges {
			if err := router.work.step(); err != nil {
				return nil, err
			}
			selected[e] = struct{}{}
		}
		for _, e := range router.graph.Edges {
			if err := router.work.step(); err != nil {
				return nil, err
			}
			if _, isSelected := selected[e]; !isSelected {
				existingEdges = append(existingEdges, e)
			}
		}
	}
	var ovgEdges []*OVGEdge
	if router.ovg != nil {
		ovgEdges = router.ovg.Edges
	}
	boxes, err := newRouteObstacleBoxes(router.graph.Nodes, existingEdges, ovgEdges, includeLabels, router.work)
	if err != nil {
		return nil, err
	}
	router.labelBoxes = boxes
	return router.labelBoxes, nil
}

func (router *ovgEdgeRouter) bindWork(ctx context.Context) error {
	if router.work == nil {
		guard, err := newRouteSearchWorkGuard(ctx, router.flavor, maxRouteSearchWorkUnits)
		if err != nil {
			return err
		}
		router.work = guard
		return nil
	}
	return router.work.bind(ctx)
}

// newSharingOVGEdgeRouter consumes one flavor's guard and shares the OVG
// indexes with other flavors when shared is supplied.
func newSharingOVGEdgeRouter(
	guard *routeSearchWorkGuard,
	ovg *OVG,
	g *layoutgraph.Graph,
	existingRoutes []*Route,
	edges []*layoutgraph.Edge,
	shared *ovgRouterShared,
) (_ *ovgEdgeRouter, err error) {
	flavor := guard.flavor
	defer func() {
		if err != nil {
			if chargeErr := guard.finish(); chargeErr != nil {
				err = chargeErr
			}
		}
	}()
	if err := guard.add(uint64(len(edges))); err != nil {
		return nil, err
	}
	orderedEdges := make([]*layoutgraph.Edge, len(edges))
	copy(orderedEdges, edges)

	clusterNodes := map[*layoutgraph.Node]struct{}{}
	for _, c := range g.Clusters {
		if err := guard.step(); err != nil {
			return nil, err
		}
		for _, cn := range c.Nodes {
			if err := guard.step(); err != nil {
				return nil, err
			}
			clusterNodes[cn] = struct{}{}
		}
	}
	for _, edge := range orderedEdges {
		if err := guard.step(); err != nil {
			return nil, err
		}
		if edge == nil || edge.From == nil || edge.To == nil {
			continue
		}
		if err := guard.reserveSum(uint64(len(edge.From.Edges)), uint64(len(edge.To.Edges))); err != nil {
			return nil, err
		}
	}
	if err := guard.reserveSort(len(orderedEdges)); err != nil {
		return nil, err
	}
	if err := guard.reserveSort(len(orderedEdges)); err != nil {
		return nil, err
	}
	flowDir := geo.NONE
	if useDirectedFlowOrder(guard.ctx) || useDirectedFacePorts(guard.ctx) || useMultiFlavorHierarchy(guard.ctx) {
		flowDir = directedGraphFlowDir(g)
	}
	sortEdgesWithFlow(flavor, orderedEdges, clusterNodes, flowDir)

	router := &ovgEdgeRouter{
		flavor:             flavor,
		graph:              g,
		ovg:                ovg,
		routes:             make([]*Route, 0),
		positionedLabels:   make([]labeling.PositionedArrowheadLabel, 0),
		edges:              orderedEdges,
		turnCost:           g.TurnCost(),
		crossingCost:       math.Max(g.CrossingCost(), g.TurnCost()*1.5),
		nonCenterPortCost:  g.NonCenterPortCost(),
		edgeSet:            newOvgEdgeSet(),
		considerNodeLabels: avoidNodeLabels(guard.ctx),
		work:               guard,
	}

	scratch := router.searchScratch()
	router.crossings, err = newSharedOVGCrossingIndexWithScratch(ovg, shared, scratch, guard)
	if err != nil {
		router.releaseSearchScratch()
		return nil, err
	}
	router.classes = pointClassesFor(ovg, shared)
	router.edgeFlags, router.overlapSlot, router.classSlot = scratch.carveRouterSlots(len(router.crossings.edges), router.classes.numClasses())
	router.crossings.edgeFlags = router.edgeFlags
	router.classRoutes = scratch.classRoutes[:0]
	router.overlapRoutes = scratch.overlapRoutes[:0]
	router.routeDirections = make(map[*Route]routeDirectionIndex)

	for _, route := range existingRoutes {
		if err := guard.step(); err != nil {
			return nil, err
		}
		if err := router.addRoute(route); err != nil {
			return nil, err
		}
	}

	if err := guard.check(); err != nil {
		return nil, err
	}
	return router, nil
}

// portOffsetFromFaceCenter returns how far port sits from the midpoint of its
// attached face on owner along that face's axis.
func portOffsetFromFaceCenter(port *OVGNode, owner *layoutgraph.Node) float64 {
	if port == nil || port.Point == nil || owner == nil || owner.TopLeft == nil {
		return 0
	}
	offset := 0.0
	if port.hasPortDirection(owner, geo.Top) || port.hasPortDirection(owner, geo.Bottom) {
		centerX := owner.TopLeft.X + math.Round(owner.Width*0.5)
		offset = math.Max(offset, math.Abs(port.X-centerX))
	}
	if port.hasPortDirection(owner, geo.Left) || port.hasPortDirection(owner, geo.Right) {
		centerY := owner.TopLeft.Y + math.Round(owner.Height*0.5)
		offset = math.Max(offset, math.Abs(port.Y-centerY))
	}
	return offset
}

// peerCanUseSide reports whether peer's center lies beyond owner's face dir,
// meaning an incident edge between owner and peer can plausibly attach to that
// face (while ignoring a wider node directly above/below whose center stays
// aligned with owner).
func peerCanUseSide(owner, peer *layoutgraph.Node, dir geo.Orientation) bool {
	if owner == nil || peer == nil || owner.TopLeft == nil || peer.TopLeft == nil {
		return false
	}
	peerCenterX := peer.TopLeft.X + peer.Width*0.5
	peerCenterY := peer.TopLeft.Y + peer.Height*0.5
	switch dir {
	case geo.Top:
		return peerCenterY < owner.TopLeft.Y
	case geo.Bottom:
		return peerCenterY > owner.TopLeft.Y+owner.Height
	case geo.Left:
		return peerCenterX < owner.TopLeft.X
	case geo.Right:
		return peerCenterX > owner.TopLeft.X+owner.Width
	default:
		return false
	}
}

// portFaceIsUncontested reports whether gEdge is the only incident edge on
// owner whose opposite endpoint extends beyond the face of port, and no routed
// edge already occupies that face's center port. Multi-edge fan/merge faces
// intentionally spread across off-center ports to avoid shared trunks and
// crossings, whereas an uncontested single-edge face should strongly prefer its
// center port.
func (router *ovgEdgeRouter) portFaceIsUncontested(owner *layoutgraph.Node, gEdge *layoutgraph.Edge, port *OVGNode) bool {
	if owner == nil || port == nil {
		return false
	}
	dirs, ok := port.portDirectionsFor(owner)
	if !ok {
		return false
	}
	for _, dir := range [...]geo.Orientation{geo.Top, geo.Bottom, geo.Left, geo.Right} {
		if !dirs.has(dir) {
			continue
		}
		for _, other := range owner.Edges {
			if other == nil || other == gEdge || other.IsLoop() || other.IsInvisible {
				continue
			}
			peer := other.From
			if peer == owner {
				peer = other.To
			}
			if peer == nil || peer == owner {
				continue
			}
			if peerCanUseSide(owner, peer, dir) {
				return false
			}
		}
		for _, candidate := range router.ovg.Ports[owner] {
			if candidate.isCenterPortOf(owner) && candidate.hasPortDirection(owner, dir) {
				if len(router.routesAtNode(candidate)) > 0 {
					return false
				}
			}
		}
	}
	return true
}

// slingshotNonCenterPortPenalty returns the non-center port penalty used when
// comparing equal-bend L- or S-shaped slingshot candidates. Multi-edge fan or
// merge faces keep zero extra penalty so sibling branches can spread across
// off-center ports without sharing trunks or crossing; uncontested single-edge
// faces strongly prefer their center port over small length savings.
func (router *ovgEdgeRouter) slingshotNonCenterPortPenalty(port *OVGNode, owner *layoutgraph.Node, gEdge *layoutgraph.Edge) float64 {
	if port.isCenterPortOf(owner) {
		return 0
	}
	if !router.portFaceIsUncontested(owner, gEdge, port) {
		return 0
	}
	penalty := router.nonCenterPortCost
	if offset := portOffsetFromFaceCenter(port, owner); offset > 0 {
		if boost := offset + 2.0; boost > penalty {
			penalty = boost
		}
	}
	return penalty
}

// slingshotCrossingPenalty ensures a crossing penalty inside findLShapedRoute
// and findSShapedRoute always dominates any pair of non-center port penalties
// plus their face-offset shortcuts.
func (router *ovgEdgeRouter) slingshotCrossingPenalty(gSource, gTarget *layoutgraph.Node) float64 {
	maxDim := 0.0
	if gSource != nil {
		maxDim = math.Max(maxDim, math.Max(gSource.Width, gSource.Height))
	}
	if gTarget != nil {
		maxDim = math.Max(maxDim, math.Max(gTarget.Width, gTarget.Height))
	}
	return math.Max(router.crossingCost, 2*router.nonCenterPortCost+2*maxDim+8.0)
}

func directedGraphFlowDir(g *layoutgraph.Graph) geo.Orientation {
	if g == nil {
		return geo.NONE
	}
	if dir := g.Direction(nil); dir != geo.NONE {
		return dir
	}
	flow := geo.NONE
	for _, n := range g.Nodes {
		if n == nil || n.Hierarchy == nil {
			continue
		}
		dir := n.ContainerDirection()
		if dir == geo.NONE {
			continue
		}
		if flow == geo.NONE {
			flow = dir
		} else if flow != dir {
			return geo.NONE
		}
	}
	return flow
}

func sortEdges(flavor RouteGenerationFlavor, edges []*layoutgraph.Edge, clusterNodes map[*layoutgraph.Node]struct{}) {
	sortEdgesWithFlow(flavor, edges, clusterNodes, geo.NONE)
}

func sortEdgesWithFlow(flavor RouteGenerationFlavor, edges []*layoutgraph.Edge, clusterNodes map[*layoutgraph.Node]struct{}, flowDir geo.Orientation) {
	switch flavor {
	case ShortestToLongest:
		xsort.StableFunc(edges, func(a, b *layoutgraph.Edge) int {
			aDistance := a.EuclideanDistance()
			bDistance := b.EuclideanDistance()
			switch {
			case aDistance < bDistance:
				return -1
			case bDistance < aDistance:
				return 1
			default:
				return 0
			}
		})
	case LongestToShortest:
		xsort.StableFunc(edges, func(a, b *layoutgraph.Edge) int {
			aDistance := a.EuclideanDistance()
			bDistance := b.EuclideanDistance()
			switch {
			case aDistance > bDistance:
				return -1
			case bDistance > aDistance:
				return 1
			default:
				return 0
			}
		})
	case TopDownLeftRight:
		flowCoords := func(n *layoutgraph.Node) (primary, secondary float64) {
			switch flowDir {
			case geo.Top:
				return -(n.TopLeft.Y + n.Height), n.TopLeft.X
			case geo.Right:
				return n.TopLeft.X, n.TopLeft.Y
			case geo.Left:
				return -(n.TopLeft.X + n.Width), n.TopLeft.Y
			default:
				return n.TopLeft.Y, n.TopLeft.X
			}
		}
		xsort.StableFunc(edges, func(a, b *layoutgraph.Edge) int {
			// Order each edge along the flow axis (upstream endpoint first).
			aFrom, aTo := a.From, a.To
			aFromP, aFromS := flowCoords(aFrom)
			aToP, aToS := flowCoords(aTo)
			if aFromP > aToP {
				aFrom, aTo = aTo, aFrom
				aFromP, aToP = aToP, aFromP
				aFromS, aToS = aToS, aFromS
			}
			bFrom, bTo := b.From, b.To
			bFromP, bFromS := flowCoords(bFrom)
			bToP, bToS := flowCoords(bTo)
			if bFromP > bToP {
				bFrom, bTo = bTo, bFrom
				bFromP, bToP = bToP, bFromP
				bFromS, bToS = bToS, bFromS
			}

			if aFromP != bFromP {
				if aFromP < bFromP {
					return -1
				}
				return 1
			}
			// a and b start in the same rank.
			if aFrom != bFrom {
				if aFromS < bFromS {
					return -1
				}
				if bFromS < aFromS {
					return 1
				}
				return cmp.Compare(aFrom.ID, bFrom.ID)
			}
			// Same upstream node, maybe different downstream targets.
			if aToP == bToP {
				if aToS < bToS {
					return -1
				}
				if bToS < aToS {
					return 1
				}
				return 0
			}
			// Route nearer-rank targets first so long skip edges yield interior corridors.
			if aToP < bToP {
				return -1
			}
			return 1
		})
	}

	// Clusters go first, looks best
	xsort.StableFunc(edges, func(a, b *layoutgraph.Edge) int {
		connectedA := false
		connectedB := false

		if _, is := clusterNodes[a.From]; is {
			connectedA = true
		} else if _, is := clusterNodes[a.To]; is {
			connectedA = true
		}
		if _, is := clusterNodes[b.From]; is {
			connectedB = true
		} else if _, is := clusterNodes[b.To]; is {
			connectedB = true
		}

		switch {
		case connectedA && !connectedB:
			return -1
		case !connectedA && connectedB:
			return 1
		default:
			return 0
		}
	})
}

// During a search, addRoute only appends. A straight-line candidate
// needs the paths chosen so far, which are not yet on the graph edges.
// Copy each path once per worker, only when a candidate needs it.
func (router *ovgEdgeRouter) materializedRoutedEdges() ([]*layoutgraph.Edge, error) {
	for _, route := range router.routes[len(router.lineEdges):] {
		if err := router.work.add(uint64(len(route.OVGNodes)) + 1); err != nil {
			return nil, err
		}
		edge := layoutgraph.NewEdge(route.GEdge.From, route.GEdge.To)
		edge.Points = route.createSegmentEndpoints()
		edge.ReversedForLayout = route.GEdge.ReversedForLayout
		edge.Style = route.GEdge.Style
		edge.MovingIcon = route.GEdge.MovingIcon
		edge.SourceArrowhead = route.GEdge.SourceArrowhead
		edge.TargetArrowhead = route.GEdge.TargetArrowhead
		edge.SourceArrowheadLabel = route.GEdge.SourceArrowheadLabel
		edge.TargetArrowheadLabel = route.GEdge.TargetArrowheadLabel
		edge.Label = route.GEdge.Label
		router.lineEdges = append(router.lineEdges, edge)
	}
	return router.lineEdges, nil
}

func (router *ovgEdgeRouter) routeLine(ctx context.Context, edge *layoutgraph.Edge) ([]*OVGNode, float64, bool, error) {
	if err := router.bindWork(ctx); err != nil {
		return nil, 0, false, err
	}
	routedEdges, err := router.materializedRoutedEdges()
	if err != nil {
		return nil, 0, false, err
	}
	fromPort, toPort, cost, err := routeLineGuarded(router.graph, edge, routedEdges, nil, router.work)

	if err != nil {
		if errors.Is(err, layoutgraph.ErrInvalidCandidate) {
			fromCenter := router.ovg.Centers[edge.From]
			toCenter := router.ovg.Centers[edge.To]
			var fromPort, toPort *geo.Point
			segment := geo.NewSegment(fromCenter.Point, toCenter.Point)
			if intersections := edge.From.Intersections(*segment); len(intersections) > 0 {
				fromPort = intersections[0]
				segment.Start = fromPort
			}
			if intersections := edge.To.Intersections(*segment); len(intersections) > 0 {
				toPort = intersections[0]
			}
			// These only happen when there's overlap. It'll look terrible regardless, so just make it work
			if fromPort == nil {
				fromPort = fromCenter.Point
			}
			if toPort == nil {
				toPort = toCenter.Point
			}
			ovgNodes := []*OVGNode{fromCenter, NewOVGNode(fromPort), NewOVGNode(toPort), toCenter}
			return ovgNodes, geo.EuclideanDistance(fromCenter.X, fromCenter.Y, toCenter.X, toCenter.Y), true, nil
		}
		return nil, 0, false, err
	}
	fromNode := router.ovg.OccupiedPoints[*fromPort]
	if fromNode == nil {
		fromNode = NewOVGNode(fromPort)
	}
	toNode := router.ovg.OccupiedPoints[*toPort]
	if toNode == nil {
		toNode = NewOVGNode(toPort)
	}
	ovgNodes := []*OVGNode{
		router.ovg.Centers[edge.From],
		fromNode,
		toNode,
		router.ovg.Centers[edge.To],
	}
	return ovgNodes, cost, false, nil
}

func (router *ovgEdgeRouter) generateRoutes(ctx context.Context, straightLineFallback bool) (resp GenerateRouteResponse) {
	resp.Flavor = router.flavor
	if err := router.bindWork(ctx); err != nil {
		resp.Err = err
		if router.work != nil {
			_ = router.work.finish()
		}
		return resp
	}
	resp.work = router.work
	defer func() {
		router.lineEdges = nil
		if err := router.work.finish(); err != nil {
			resp.Err = err
			resp.Routes = nil
		}
	}()

	totalDistance := 0.0
	for _, edge := range router.edges {
		if router.bound != nil && router.bound.lost(resp.BlindFallbackCount, totalDistance) {
			resp.Err = errDominatedFlavor
			return resp
		}
		if err := router.work.step(); err != nil {
			resp.Err = err
			return resp
		}
		var distance float64
		var ovgNodes []*OVGNode
		var err error
		usedBlindFallback := false

		skipSlingshot, err := router.skipSlingshotForDirectedFace(ctx, edge)
		if err != nil {
			resp.Err = err
			return resp
		}
		if isDiamondNode(edge.From) || isDiamondNode(edge.To) {
			skipSlingshot = true
		}
		if !skipSlingshot && !avoidNodeLabels(ctx) {
			ovgNodes, distance, err = router.slingshot(ctx, edge)
			if err != nil {
				if straightLineFallback && !errors.Is(err, errRouteStageWorkLimit) && !errors.Is(err, errRouteSearchWorkLimit) && !isContextTermination(err) {
					var blind bool
					ovgNodes, distance, blind, err = router.routeLine(ctx, edge)
					if err == nil {
						usedBlindFallback = blind
					}
				}
				if err != nil {
					resp.Err = err
					return resp
				}
			}
			if router.considerNodeLabels && len(ovgNodes) > 1 {
				boxes, err := router.ensureLabelBoxes(true)
				if err != nil {
					resp.Err = err
					return resp
				}
				intersects, err := boxes.routeIntersectsEdgeLabel(ovgNodes, edge, router.work)
				if err != nil {
					resp.Err = err
					return resp
				}
				if intersects {
					ovgNodes = nil
					distance = 0
					usedBlindFallback = false
				}
			}
		}
		if len(ovgNodes) <= 1 {
			ovgNodes, distance, err = router.search(ctx, edge)
			if isContextTermination(err) || errors.Is(err, errRouteStageWorkLimit) || errors.Is(err, errRouteSearchWorkLimit) {
				resp.Err = err
				return resp
			}
			if err != nil {
				if straightLineFallback {
					// Phase 2: before resorting to an obstacle-blind straight line,
					// retry orthogonal OVG search allowing traversal through
					// unrelated container whitespace at a steep penalty while
					// still blocking all leaf shapes and avoiding labels.
					ovgNodes, distance, err = router.searchWithOptions(ctx, edge, true)
					if isContextTermination(err) || errors.Is(err, errRouteStageWorkLimit) || errors.Is(err, errRouteSearchWorkLimit) {
						resp.Err = err
						return resp
					}
					if err != nil {
						var blind bool
						ovgNodes, distance, blind, err = router.routeLine(ctx, edge)
						if err == nil {
							usedBlindFallback = blind
						}
					}
				}
				if err != nil {
					resp.Err = err
					return resp
				}
			}
			if len(ovgNodes) <= 1 {
				message := fmt.Sprintf("Route '%s' has size %v", edge.DebugID(), len(ovgNodes))
				resp.Err = invariant.New(message)
				return resp
			}
		}

		totalDistance += distance
		if usedBlindFallback {
			resp.BlindFallbackCount++
		}
		err = router.addRoute(&Route{
			blind:    usedBlindFallback,
			GEdge:    edge,
			OVGNodes: ovgNodes,
			FromPort: *ovgNodes[1].Point,
			ToPort:   *ovgNodes[len(ovgNodes)-2].Point,
		})
		if err != nil {
			resp.Err = err
			return resp
		}
	}

	resp.Routes = router.routes
	resp.Distance = totalDistance
	return resp
}

func diamondFanSourceCorner(gSource, gTarget *layoutgraph.Node) (geo.Orientation, bool) {
	if !isDiamondNode(gSource) || gSource.IsContainer() || gSource.TopLeft == nil || gTarget == nil || gTarget.TopLeft == nil {
		return geo.NONE, false
	}
	var outTargets []*layoutgraph.Node
	for _, e := range gSource.Edges {
		if e.IsInvisible || e.From != gSource || e.To == nil || e.To == gSource || e.To.TopLeft == nil {
			continue
		}
		if e.To.Container != gSource.Container {
			return geo.NONE, false
		}
		dup := false
		for _, existing := range outTargets {
			if existing == e.To {
				dup = true
				break
			}
		}
		if !dup {
			outTargets = append(outTargets, e.To)
		}
	}
	if len(outTargets) != 2 && len(outTargets) != 3 {
		return geo.NONE, false
	}

	dLeft, dTop := gSource.TopLeft.X, gSource.TopLeft.Y
	dRight, dBottom := dLeft+gSource.Width, dTop+gSource.Height
	dCX, dCY := dLeft+gSource.Width/2, dTop+gSource.Height/2

	allBelow, allAbove, allRight, allLeft := true, true, true, true
	for _, t := range outTargets {
		if t.TopLeft.Y < dBottom {
			allBelow = false
		}
		if t.TopLeft.Y+t.Height > dTop {
			allAbove = false
		}
		if t.TopLeft.X < dRight {
			allRight = false
		}
		if t.TopLeft.X+t.Width > dLeft {
			allLeft = false
		}
	}

	if allBelow || allAbove {
		xsort.Func(outTargets, func(a, b *layoutgraph.Node) int {
			return cmp.Compare(a.TopLeft.X+a.Width/2, b.TopLeft.X+b.Width/2)
		})
		if len(outTargets) == 2 {
			c0 := outTargets[0].TopLeft.X + outTargets[0].Width/2
			c1 := outTargets[1].TopLeft.X + outTargets[1].Width/2
			// Only assign Left/Right when the two branches genuinely straddle
			// the diamond's center axis; a spine-aligned child keeps Bottom/Top.
			if c0 < dCX-layoutgraph.AxisAlignmentTolerance && c1 > dCX+layoutgraph.AxisAlignmentTolerance {
				if gTarget == outTargets[0] {
					return geo.Left, true
				}
				if gTarget == outTargets[1] {
					return geo.Right, true
				}
			}
			return geo.NONE, false
		}
		forward := geo.Bottom
		if allAbove {
			forward = geo.Top
		}
		switch gTarget {
		case outTargets[0]:
			return geo.Left, true
		case outTargets[1]:
			return forward, true
		case outTargets[2]:
			return geo.Right, true
		}
		return geo.NONE, false
	}

	if allRight || allLeft {
		xsort.Func(outTargets, func(a, b *layoutgraph.Node) int {
			return cmp.Compare(a.TopLeft.Y+a.Height/2, b.TopLeft.Y+b.Height/2)
		})
		if len(outTargets) == 2 {
			c0 := outTargets[0].TopLeft.Y + outTargets[0].Height/2
			c1 := outTargets[1].TopLeft.Y + outTargets[1].Height/2
			if c0 < dCY-layoutgraph.AxisAlignmentTolerance && c1 > dCY+layoutgraph.AxisAlignmentTolerance {
				if gTarget == outTargets[0] {
					return geo.Top, true
				}
				if gTarget == outTargets[1] {
					return geo.Bottom, true
				}
			}
			return geo.NONE, false
		}
		forward := geo.Right
		if allLeft {
			forward = geo.Left
		}
		switch gTarget {
		case outTargets[0]:
			return geo.Top, true
		case outTargets[1]:
			return forward, true
		case outTargets[2]:
			return geo.Bottom, true
		}
		return geo.NONE, false
	}

	return geo.NONE, false
}

// diamondTargetEntryPreferences reports corners of a target diamond that are
// reserved for its own symmetric outgoing decision fan, along with a shared
// entry corner when multiple incoming edges arrive opposite that fan (e.g. two
// upstream sources merging into Top while Left and Right carry Yes/No branches).
func diamondTargetEntryPreferences(gSource, gTarget *layoutgraph.Node) (reserved [4]bool, sharedEntry geo.Orientation) {
	sharedEntry = geo.NONE
	if !isDiamondNode(gTarget) || gTarget.IsContainer() || gTarget.TopLeft == nil || gSource == nil || gSource.TopLeft == nil {
		return reserved, sharedEntry
	}
	hasReserved := false
	hasBelow, hasAbove, hasRight, hasLeft := false, false, false, false
	dLeft, dTop := gTarget.TopLeft.X, gTarget.TopLeft.Y
	dRight, dBottom := dLeft+gTarget.Width, dTop+gTarget.Height
	for _, e := range gTarget.Edges {
		if e.IsInvisible || e.From != gTarget || e.To == nil || e.To == gTarget || e.To.TopLeft == nil {
			continue
		}
		corner, ok := diamondFanSourceCorner(gTarget, e.To)
		if !ok {
			continue
		}
		hasReserved = true
		switch corner {
		case geo.Top:
			reserved[0] = true
		case geo.Left:
			reserved[1] = true
		case geo.Bottom:
			reserved[2] = true
		case geo.Right:
			reserved[3] = true
		}
		if e.To.TopLeft.Y >= dBottom {
			hasBelow = true
		}
		if e.To.TopLeft.Y+e.To.Height <= dTop {
			hasAbove = true
		}
		if e.To.TopLeft.X >= dRight {
			hasRight = true
		}
		if e.To.TopLeft.X+e.To.Width <= dLeft {
			hasLeft = true
		}
	}
	if !hasReserved {
		return reserved, sharedEntry
	}
	// If this incoming edge arrives from the side opposite the outgoing fan,
	// allow multiple same-side incoming edges to merge cleanly on that entry corner.
	switch {
	case hasBelow && gSource.TopLeft.Y+gSource.Height <= dTop:
		sharedEntry = geo.Top
	case hasAbove && gSource.TopLeft.Y >= dBottom:
		sharedEntry = geo.Bottom
	case hasRight && gSource.TopLeft.X+gSource.Width <= dLeft:
		sharedEntry = geo.Left
	case hasLeft && gSource.TopLeft.X >= dRight:
		sharedEntry = geo.Right
	}
	return reserved, sharedEntry
}

func diamondOrientationReserved(reserved [4]bool, port *OVGNode, owner *layoutgraph.Node) bool {
	return (reserved[0] && port.hasPortDirection(owner, geo.Top)) ||
		(reserved[1] && port.hasPortDirection(owner, geo.Left)) ||
		(reserved[2] && port.hasPortDirection(owner, geo.Bottom)) ||
		(reserved[3] && port.hasPortDirection(owner, geo.Right))
}

// Among center ports, slightly favor going through center ports where the mirrored center port is occupied
// So if a node has a route going through its left center port, another route going through the right center port looks nicely symmetrical
func (router *ovgEdgeRouter) centerSymmetricalPorts(ctx context.Context, gSource, gTarget *layoutgraph.Node, sourcePortsUsed, targetPortsUsed map[geo.Point]bool) (map[*OVGNode]struct{}, error) {
	var nodeIsCenterSymmetricalPort map[*OVGNode]struct{}
	if err := router.work.reserveSum(uint64(len(router.ovg.Ports[gSource])), uint64(len(router.ovg.Ports[gTarget]))); err != nil {
		return nil, err
	}
	for i, node := range [2]*layoutgraph.Node{gSource, gTarget} {
		used := sourcePortsUsed
		if i == 1 {
			used = targetPortsUsed
		}
		if len(used) == 0 {
			continue
		}
		mirrors := node.MirroredPorts()
		for _, port := range router.ovg.Ports[node] {
			if err := router.work.step(); err != nil {
				return nil, err
			}
			if opposite, ok := mirrors[*port.Point]; ok {
				if _, occupied := used[opposite]; occupied {
					if nodeIsCenterSymmetricalPort == nil {
						nodeIsCenterSymmetricalPort = make(map[*OVGNode]struct{})
					}
					nodeIsCenterSymmetricalPort[port] = struct{}{}
				}
			}
		}
	}

	if err := checkEdgeRoutingCanceled(ctx); err != nil {
		return nil, err
	}
	return nodeIsCenterSymmetricalPort, nil
}

func (router *ovgEdgeRouter) usedPorts(
	ctx context.Context,
	gEdge *layoutgraph.Edge,
	gSource, gTarget *layoutgraph.Node,
	source, target *OVGNode,
	sourceClusterNodes, targetClusterNodes map[*layoutgraph.Node]bool,
	undesirableClusterArrangement bool,
) (map[geo.Point]bool, map[geo.Point]bool, map[geo.Point]bool, map[geo.Point]bool, map[geo.Point]bool, map[geo.Point]bool, error) {
	sourcePortsUsed, targetPortsUsed, duplicateSourcePortsUsed, duplicateTargetPortsUsed, sharedClusterSourcePortsUsed, sharedClusterTargetPortsUsed := router.searchScratch().borrowUsedPortMaps()

	work := router.work
	workFastLimit := work.fastLimit()
	elasticSeparate := useElasticMultiPorts(ctx)
	edgeHasTargetArrow := gEdge.HasTargetArrow()
	edgeHasSourceArrow := gEdge.HasSourceArrow()
	edgeIsDirected := gEdge.IsDirected()
	sourcePorts := router.ovg.Ports[gSource]
	targetPorts := router.ovg.Ports[gTarget]

	endpoints := [2]*OVGNode{source, target}
	for _, node := range endpoints {
		if work.used < workFastLimit {
			work.used++
		} else {
			if err := work.step(); err != nil {
				return nil, nil, nil, nil, nil, nil, err
			}
			workFastLimit = work.fastLimit()
		}
		// we might process the same route, but since it's just assigning to maps, it's fine
		for _, route := range router.routesAtNode(node) {
			if work.used < workFastLimit {
				work.used++
			} else {
				if err := work.step(); err != nil {
					return nil, nil, nil, nil, nil, nil, err
				}
				workFastLimit = work.fastLimit()
			}
			if route.GEdge.IsInvisible {
				continue
			}
			if (route.GEdge.From != gSource) && (route.GEdge.To != gSource) && (route.GEdge.From != gTarget) && (route.GEdge.To != gTarget) {
				continue
			}

			// note ports of duplicate connections
			if (route.GEdge.From == gSource) && (route.GEdge.To == gTarget) {
				duplicateSourcePortsUsed[route.FromPort] = true
				duplicateTargetPortsUsed[route.ToPort] = true
			}

			// If we're going to or coming from a cluster, then we penalize going through port nodes which
			// are not shared by other nodes of the cluster, which has the effect of making cluster nodes share
			// routes
			// ClusterPortSharing Step 1.
			// we want the same port if a cluster route has the same source or target so record it here.
			// Under WithElasticMultiPorts, skip forcing arrowed terminals onto a shared port so
			// quality-gated elastic candidates can separate stacked arrowheads (HiddenTerminals).
			if !undesirableClusterArrangement && edgesCanShareStem(gEdge, route.GEdge) {
				if !(elasticSeparate && edgeHasTargetArrow) && route.GEdge.To == gTarget && sameOptionalInt(route.GEdge.ToTableColumnIndex, gEdge.ToTableColumnIndex) {
					if _, is := sourceClusterNodes[route.GEdge.From]; is {
						sharedClusterTargetPortsUsed[route.ToPort] = true
					}
				}
				if !(elasticSeparate && edgeHasSourceArrow) && route.GEdge.From == gSource && sameOptionalInt(route.GEdge.FromTableColumnIndex, gEdge.FromTableColumnIndex) {
					if _, is := targetClusterNodes[route.GEdge.To]; is {
						sharedClusterSourcePortsUsed[route.FromPort] = true
					}
				}
				if !edgeIsDirected && !route.GEdge.IsDirected() {
					if !(elasticSeparate && edgeHasTargetArrow) && route.GEdge.From == gTarget && sameOptionalInt(route.GEdge.FromTableColumnIndex, gEdge.ToTableColumnIndex) {
						if _, is := sourceClusterNodes[route.GEdge.To]; is {
							sharedClusterTargetPortsUsed[route.FromPort] = true
						}
					}
					if !(elasticSeparate && edgeHasSourceArrow) && route.GEdge.To == gSource && sameOptionalInt(route.GEdge.ToTableColumnIndex, gEdge.FromTableColumnIndex) {
						if _, is := targetClusterNodes[route.GEdge.From]; is {
							sharedClusterSourcePortsUsed[route.ToPort] = true
						}
					}
				}
			}

			for _, routeNode := range route.OVGNodes {
				if work.used < workFastLimit {
					work.used++
				} else {
					if err := work.step(); err != nil {
						return nil, nil, nil, nil, nil, nil, err
					}
					workFastLimit = work.fastLimit()
				}
				if work.used+uint64(len(sourcePorts)) <= workFastLimit {
					var steps uint64
					for _, portNode := range sourcePorts {
						steps++
						if routeNode == portNode {
							sourcePortsUsed[*portNode.Point] = true
							break
						}
					}
					work.used += steps
				} else {
					for _, portNode := range sourcePorts {
						if err := work.step(); err != nil {
							return nil, nil, nil, nil, nil, nil, err
						}
						if routeNode == portNode {
							sourcePortsUsed[*portNode.Point] = true
							break
						}
					}
					workFastLimit = work.fastLimit()
				}
				if work.used+uint64(len(targetPorts)) <= workFastLimit {
					var steps uint64
					for _, portNode := range targetPorts {
						steps++
						if routeNode == portNode {
							targetPortsUsed[*portNode.Point] = true
							break
						}
					}
					work.used += steps
				} else {
					for _, portNode := range targetPorts {
						if err := work.step(); err != nil {
							return nil, nil, nil, nil, nil, nil, err
						}
						if routeNode == portNode {
							targetPortsUsed[*portNode.Point] = true
							break
						}
					}
					workFastLimit = work.fastLimit()
				}
			}
		}
	}
	if err := checkEdgeRoutingCanceled(ctx); err != nil {
		return nil, nil, nil, nil, nil, nil, err
	}
	return sourcePortsUsed, targetPortsUsed, duplicateSourcePortsUsed, duplicateTargetPortsUsed, sharedClusterSourcePortsUsed, sharedClusterTargetPortsUsed, nil
}

// Most optimizations in the search function are related to reducing allocations by:
// 1. Reusing temporary slices for occupiedEdges, overlappingEdges, and nodeLabelBoxes
// 2. Using preallocated maps for fromFacingPorts, toFacingPorts, blockedSourcePorts, and blockedTargetPorts
// 3. Reusing routePoints when creating positioned arrowhead labels
// 4. Using explicit nil checks to avoid unnecessary allocations
// 5. Reducing heap allocations by reusing existing data structures
//
// These optimizations significantly reduce the number of allocations and memory usage
// in the hot path of the edge routing algorithm.

// Basically Dijkstra's shortest path with some other checks for overlap and alternative routes
func (router *ovgEdgeRouter) search(ctx context.Context, gEdge *layoutgraph.Edge) ([]*OVGNode, float64, error) {
	return router.searchWithOptions(ctx, gEdge, false)
}

func (router *ovgEdgeRouter) searchWithOptions(ctx context.Context, gEdge *layoutgraph.Edge, allowUnrelatedContainers bool) ([]*OVGNode, float64, error) {
	if err := router.bindWork(ctx); err != nil {
		return nil, 0, err
	}
	g := router.ovg
	originalGraph := router.graph
	gSource := gEdge.From
	gTarget := gEdge.To
	source := g.Centers[gSource]
	target := g.Centers[gTarget]
	var routePoints [2]*geo.Point

	// Get maps from pool to reduce allocations
	fromFacingPorts := borrowPortMap()
	defer returnPortMap(fromFacingPorts)
	toFacingPorts := borrowPortMap()
	defer returnPortMap(toFacingPorts)

	// When labels are obstacles (incremental RouteEdges or explicit label
	// avoidance), every labelled node other than the edge's endpoints and every
	// pre-existing placed edge label contribute an obstacle box. Outside icons
	// are already positioned before routing, so they are included whenever
	// present. The boxes and their per-edge intersections are cached on the
	// router (see routeLabelBoxes).
	nodeLabelBoxCount := 0
	boxes, err := router.ensureLabelBoxes(router.considerNodeLabels)
	if err != nil {
		return nil, 0, err
	}
	for i := range boxes.boxes {
		if err := router.work.step(); err != nil {
			return nil, 0, err
		}
		if boxes.appliesTo(i, gEdge) {
			nodeLabelBoxCount++
		}
	}

	overlap := false
	// That's fine, could be overlapped
	fromOrientation := gSource.Orientation(gTarget)
	if fromOrientation == geo.NONE {
		overlap = true
	}
	toOrientation := gTarget.Orientation(gSource)
	if toOrientation == geo.NONE {
		overlap = true
	}

	if !allowUnrelatedContainers {
		quickRoute, distance, quickErr := router.quickRoute(ctx, gEdge, overlap, fromOrientation)
		if quickErr != nil {
			return nil, 0, quickErr
		}
		if quickRoute != nil {
			intersects := false
			if router.considerNodeLabels {
				if avoidNodeLabels(ctx) {
					intersects, err = router.labelBoxes.routeIntersectsAnyLabel(quickRoute, gEdge, router.work)
				} else {
					intersects, err = router.labelBoxes.routeIntersectsEdgeOrContainerTitle(quickRoute, gEdge, router.work)
				}
				if err != nil {
					return nil, 0, err
				}
			}
			if !intersects {
				return quickRoute, distance, nil
			}
		}
	}

	labelBoxHitCost := router.turnCost
	avoidLabels := avoidNodeLabels(ctx)
	if avoidLabels {
		labelBoxHitCost = router.turnCost * 4
	}
	// Detouring around an already-placed edge label between aligned endpoints
	// requires a 4-turn U-detour plus detour wire length, so price pre-existing
	// edge-label hits above 4 turns.
	edgeLabelBoxHitCost := router.turnCost * 8
	// Quick routes need no search scratch. For the next search, advance the
	// generation counter in O(1) while preserving exact work-guard charges.
	nodeCount := len(g.Nodes)
	firstSearch := len(router.states) != nodeCount
	if firstSearch {
		if err := router.work.reserveProduct(uint64(nodeCount), 4); err != nil {
			return nil, 0, err
		}
		router.carveSearchState(nodeCount)
	} else {
		if err := router.work.reserveProduct(uint64(router.touchedCount), 3); err != nil {
			return nil, 0, err
		}
		router.resetSearchState()
	}
	states := router.states
	touchedBits := router.touchedBits
	ovgNodes := g.Nodes
	scratch := router.searchScratch()
	occupiedEdges := scratch.occupiedEdges[:0]
	overlappingEdges := scratch.overlappingEdges[:0]
	defer func() {
		scratch.occupiedEdges = occupiedEdges[:0]
		scratch.overlappingEdges = overlappingEdges[:0]
	}()

	var nonAncestors layoutgraph.Nodes
	if gEdge.SourceArrowheadLabel != nil || gEdge.TargetArrowheadLabel != nil {
		nonAncestors, err = filterEdgeAncestorsGuarded(gEdge, router.graph.Nodes, router.work)
		if err != nil {
			return nil, 0, err
		}
	}

	sourceContainer, err := routeSearchVisibleContainer(router.work, gSource)
	if err != nil {
		return nil, 0, err
	}
	targetContainer, err := routeSearchVisibleContainer(router.work, gTarget)
	if err != nil {
		return nil, 0, err
	}
	var allowedContainersBuf [8]*layoutgraph.Node
	allowedContainers := allowedContainersBuf[:0]
	for _, start := range []*layoutgraph.Node{sourceContainer, targetContainer} {
		for cur := start; cur != nil; {
			if err := router.work.step(); err != nil {
				return nil, 0, err
			}
			if !slices.Contains(allowedContainers, cur) {
				allowedContainers = append(allowedContainers, cur)
			}
			switch {
			case cur.Container != nil:
				cur = cur.Container
			case cur.Cluster != nil:
				cur = cur.Cluster.Vessel
			case cur.Sequence != nil:
				cur = cur.Sequence.Vessel
			default:
				cur = nil
			}
		}
	}
	isSourceDescendantOfTarget, err := routeSearchIsDescendantOf(router.work, gSource, gTarget)
	if err != nil {
		return nil, 0, err
	}
	isTargetDescendantOfSource, err := routeSearchIsDescendantOf(router.work, gTarget, gSource)
	if err != nil {
		return nil, 0, err
	}

	// Fast access to find if a node is a cluster node (cluster nodes sharing routes is nice)
	sourceClusterNodes, targetClusterNodes, err := sourceAndTargetClusterNodesGuarded(originalGraph, gSource, gTarget, router.work)
	if err != nil {
		return nil, 0, err
	}
	isSourceCluster := len(sourceClusterNodes) > 0
	isTargetCluster := len(targetClusterNodes) > 0

	undesirableClusterArrangement := router.isUndesirableClusterArrangement(gSource, gTarget)

	// These ports are populated source/target is a cluster, and the orientation is nonambiguous (e.g. not diagonal)
	// When such a case arises, we want to prefer edges that make the connections face-to-face

	var allowSrcPortSharing, allowDstPortSharing bool
	preferFromFacingPorts := false
	preferToFacingPorts := false
	prohibitDirectedSharedTrunk := false
	var nestedTurn directedNestedTurn
	nonFacingPortsCost := 0.0
	preferFromFacingPorts, preferToFacingPorts, prohibitDirectedSharedTrunk, nestedTurn, err = router.populateDirectedForwardFacingPorts(
		ctx, gEdge, gSource, gTarget, fromFacingPorts, toFacingPorts,
	)
	if err != nil {
		return nil, 0, err
	}
	router.activeNestedTurn = nestedTurn
	defer func() {
		router.activeNestedTurn = directedNestedTurn{}
	}()
	if prohibitDirectedSharedTrunk {
		// Strongly prefer the dedicated forward-face slot over side walls or extra
		// turns, without forcing Dijkstra into 2+ extra crossings if blocked.
		nonFacingPortsCost = math.Max(router.crossingCost*1.75, math.Max(router.turnCost*4, 400.0))
	} else if (isSourceCluster || isTargetCluster) && !undesirableClusterArrangement {
		// use facing ports for properly arranged clusters
		// Diamond hubs with <= 4 incident edges fan branches out distinct corners
		// rather than collapsing all outgoing decisions onto one corner stem.
		diamondSourceFan := isDiamondNode(gSource) && !isSourceCluster && len(gSource.Edges) <= 4
		preferFromFacingPorts = !diamondSourceFan
		preferToFacingPorts = true
		nonFacingPortsCost = router.turnCost * 2
		if preferFromFacingPorts {
			for _, port := range gSource.PortsByOrientation(fromOrientation.GetOpposite()) {
				if err := router.work.step(); err != nil {
					return nil, 0, err
				}
				fromFacingPorts[port] = true
			}
		}
		for _, port := range gTarget.PortsByOrientation(toOrientation.GetOpposite()) {
			if err := router.work.step(); err != nil {
				return nil, 0, err
			}
			toFacingPorts[port] = true
		}
	}

	var sharedRouteCost float64 = basicallyInfinity
	blockedSourcePorts := borrowPortMap()
	defer returnPortMap(blockedSourcePorts)
	blockedTargetPorts := borrowPortMap()
	defer returnPortMap(blockedTargetPorts)

	if !gEdge.HasTableColumn() {
		if err := router.work.reserveProduct(uint64(len(router.ovg.Ports[gSource])), uint64(len(router.ovg.Ports[gTarget]))); err != nil {
			return nil, 0, err
		}
		// Copy overlapping ports into our pooled maps
		sourceOverlaps := gSource.OverlappingPorts(gTarget)
		maps.Copy(blockedSourcePorts, sourceOverlaps)
		targetOverlaps := gTarget.OverlappingPorts(gSource)
		maps.Copy(blockedTargetPorts, targetOverlaps)
	} else {
		sourcePorts, targetPorts, err := router.tablePorts(gEdge, gSource, gTarget, false)
		if err != nil {
			return nil, 0, err
		}
		// A column end may only use its column's ports, and may share them
		// with routes attached to that exact same column.
		switch {
		case gEdge.IsBetweenTableColumns():
			sharedRouteCost = basicallyInfinity / 10
			allowSrcPortSharing = true
			allowDstPortSharing = true
			if err := router.blockPortsOutside(gSource, sourcePorts, blockedSourcePorts); err != nil {
				return nil, 0, err
			}
			if err := router.blockPortsOutside(gTarget, targetPorts, blockedTargetPorts); err != nil {
				return nil, 0, err
			}
			if err := router.markAdjacentColumnNodes(gSource, *gEdge.FromTableColumnIndex, gTarget, targetClusterNodes); err != nil {
				return nil, 0, err
			}
			if err := router.markAdjacentColumnNodes(gTarget, *gEdge.ToTableColumnIndex, gSource, sourceClusterNodes); err != nil {
				return nil, 0, err
			}
		case gEdge.FromTableColumnIndex != nil:
			allowSrcPortSharing = true
			if err := router.blockPortsOutside(gSource, sourcePorts, blockedSourcePorts); err != nil {
				return nil, 0, err
			}
			if err := router.markAdjacentColumnNodes(gSource, *gEdge.FromTableColumnIndex, gTarget, targetClusterNodes); err != nil {
				return nil, 0, err
			}
		case gEdge.ToTableColumnIndex != nil:
			allowDstPortSharing = true
			if err := router.blockPortsOutside(gTarget, targetPorts, blockedTargetPorts); err != nil {
				return nil, 0, err
			}
			if err := router.markAdjacentColumnNodes(gTarget, *gEdge.ToTableColumnIndex, gSource, sourceClusterNodes); err != nil {
				return nil, 0, err
			}
		}
	}

	idealAxes, numIdealAxes := idealTurnAxesFixed(gSource, gTarget)
	var idealAxis0IsX, idealAxis1IsX bool
	var idealAxis0Val, idealAxis1Val float64
	if numIdealAxes > 0 {
		idealAxis0IsX, idealAxis0Val = idealAxes[0].isX, idealAxes[0].val
	}
	if numIdealAxes > 1 {
		idealAxis1IsX, idealAxis1Val = idealAxes[1].isX, idealAxes[1].val
	}

	sourcePortsUsed, targetPortsUsed, duplicateSourcePortsUsed, duplicateTargetPortsUsed, sharedClusterSourcePortsUsed, sharedClusterTargetPortsUsed, err := router.usedPorts(
		ctx, gEdge, gSource, gTarget, source, target, sourceClusterNodes, targetClusterNodes, undesirableClusterArrangement,
	)
	if err != nil {
		return nil, 0, err
	}
	// Also suppress stale cluster port-sharing penalties when this edge has a
	// dedicated monotonic port on a stretched directed hub, or when a diamond
	// hub's outgoing branches fit onto its distinct corners.
	if prohibitDirectedSharedTrunk {
		clear(sharedClusterSourcePortsUsed)
		clear(sharedClusterTargetPortsUsed)
	}
	if isDiamondNode(gSource) && !isSourceCluster && len(gSource.Edges) <= 4 {
		clear(sharedClusterSourcePortsUsed)
	}
	var diamondMirroredSourcePorts map[*OVGNode]struct{}
	var diamondPreferredSourceCorner geo.Orientation
	hasDiamondPreferredSourceCorner := false
	if isDiamondNode(gSource) {
		diamondPreferredSourceCorner, hasDiamondPreferredSourceCorner = diamondFanSourceCorner(gSource, gTarget)
		sameRoleUsed := make(map[geo.Point]bool)
		for _, route := range router.routesAtNode(source) {
			if route.GEdge.IsInvisible || route.GEdge.From != gSource {
				continue
			}
			sameRoleUsed[route.FromPort] = true
		}
		if len(sameRoleUsed) > 0 {
			diamondMirroredSourcePorts = make(map[*OVGNode]struct{})
			mirrored := gSource.MirroredPorts()
			for _, port := range router.ovg.Ports[gSource] {
				if m, ok := mirrored[*port.Point]; ok && sameRoleUsed[m] {
					diamondMirroredSourcePorts[port] = struct{}{}
				}
			}
		}
	}
	var diamondTargetReserved [4]bool
	diamondTargetSharedEntry := geo.NONE
	if isDiamondNode(gTarget) {
		diamondTargetReserved, diamondTargetSharedEntry = diamondTargetEntryPreferences(gSource, gTarget)
	}
	nodeIsCenterSymmetricalPort, err := router.centerSymmetricalPorts(ctx, gSource, gTarget, sourcePortsUsed, targetPortsUsed)
	if err != nil {
		return nil, 0, err
	}

	if !router.fixedOverlapsSet {
		overlapNodes := router.ovg.NodesInsideBoundingBox
		if len(overlapNodes) == 0 {
			overlapNodes = originalGraph.Nodes
		}
		router.fixedOverlaps, err = fixedOverlapsForRoute(layoutgraph.Nodes(overlapNodes), router.work)
		if err != nil {
			return nil, 0, err
		}
		router.fixedOverlapsSet = true
	}
	fixedOverlaps := router.fixedOverlaps

	work := router.work
	directedFacePorts := useDirectedFacePorts(ctx)
	elasticMultiPorts := useElasticMultiPorts(ctx)
	directedOrElasticPorts := directedFacePorts || elasticMultiPorts
	sourceIsDiamond := isDiamondNode(gSource)
	targetIsDiamond := isDiamondNode(gTarget)
	sourceOrTargetAncestor := isSourceDescendantOfTarget || isTargetDescendantOfSource
	sameSourceTargetContainer := sourceContainer != nil && sourceContainer == targetContainer && !sourceOrTargetAncestor
	directedScopeHasFlow := directedFacePorts && gEdge.TargetArrowhead != layoutgraph.NoArrowhead &&
		(directedScopeFlowDir(gSource) != geo.NONE || directedScopeFlowDir(gTarget) != geo.NONE)
	edgeHasSourceArrow := gEdge.HasSourceArrow()
	edgeHasTargetArrow := gEdge.HasTargetArrow()
	var sourceLength, targetLength float64
	if gSource.GridCell || gTarget.GridCell {
		sourceLength, _ = gEdge.MarkerSize(gEdge.SourceArrowhead)
		targetLength, _ = gEdge.MarkerSize(gEdge.TargetArrowhead)
	}
	edgeIsDirected := gEdge.IsDirected()
	hasPositionedLabels := len(router.positionedLabels) > 0
	hasSourceArrowLabel := gEdge.SourceArrowheadLabel != nil
	hasTargetArrowLabel := gEdge.TargetArrowheadLabel != nil
	hasFixedOverlaps := len(fixedOverlaps) > 0
	hasEvenCluster := gEdge.From.Cluster != nil &&
		gSource.Cluster.Arrangement == gSource.Cluster.DesiredArrangement &&
		len(gEdge.From.Cluster.Nodes)%2 == 0
	idealHitMultiplier := idealTurnMultiplier
	if hasEvenCluster {
		idealHitMultiplier = idealTurnEvenClusterMultiplier
	}
	type positionedLabelBounds struct {
		left, top, right, bottom float64
		valid                    bool
	}
	var labelBoundsBuf [16]positionedLabelBounds
	var labelBounds []positionedLabelBounds
	hasValidLabelBox := false
	uLeft, uTop := math.Inf(1), math.Inf(1)
	uRight, uBottom := math.Inf(-1), math.Inf(-1)
	if hasPositionedLabels {
		nLbl := len(router.positionedLabels)
		if nLbl <= len(labelBoundsBuf) {
			labelBounds = labelBoundsBuf[:nLbl]
		} else {
			labelBounds = make([]positionedLabelBounds, nLbl)
		}
		for i := range router.positionedLabels {
			box := &router.positionedLabels[i].Box
			if box.TopLeft == nil {
				continue
			}
			l := math.Min(box.TopLeft.X, box.TopLeft.X+box.Width)
			r := math.Max(box.TopLeft.X, box.TopLeft.X+box.Width)
			t := math.Min(box.TopLeft.Y, box.TopLeft.Y+box.Height)
			b := math.Max(box.TopLeft.Y, box.TopLeft.Y+box.Height)
			if l != l || r != r || t != t || b != b {
				continue
			}
			labelBounds[i] = positionedLabelBounds{left: l, top: t, right: r, bottom: b, valid: true}
			hasValidLabelBox = true
			if l < uLeft {
				uLeft = l
			}
			if r > uRight {
				uRight = r
			}
			if t < uTop {
				uTop = t
			}
			if b > uBottom {
				uBottom = b
			}
		}
	}
	workHasDone := work.done != nil
	workFastLimit := work.fastLimit()

	// Hoist dense index slices and the shared pointer-free CSR search graph so
	// interior grid steps touch zero *OVGNode, *geo.Point, or *OVGEdge pointers.
	if firstSearch && g.immutable && nodeCount >= minTurnGraphNodes {
		// Charge both component scans to each order independently. The shared
		// graph is built by whichever worker arrives first.
		if err := work.add(uint64(nodeCount)*4 + uint64(len(g.Edges))*4); err != nil {
			return nil, 0, err
		}
	}
	sg := g.getSearchGraph()
	sgNodes := sg.nodes
	adjEdges := sg.adjEdges
	hasContainerMask := len(sg.containers) <= 64 && len(sgNodes) == len(ovgNodes)
	var allowedContainerMask uint64
	var sourceCID uint16
	if hasContainerMask {
		allowedContainerMask = 1 // bit 0 == nil container
		for cid := 1; cid < len(sg.containers); cid++ {
			c := sg.containers[cid]
			if c == sourceContainer {
				sourceCID = uint16(cid)
			}
			if slices.Contains(allowedContainers, c) {
				allowedContainerMask |= uint64(1) << uint(cid)
			} else if hasFixedOverlaps {
				if _, in := fixedOverlaps[c]; in && (c.DoesOverlapExact(gSource) || c.DoesOverlapExact(gTarget)) {
					allowedContainerMask |= uint64(1) << uint(cid)
				}
			}
		}
	}
	sourceIdx := int32(source.Index)
	targetIdx := int32(target.Index)
	classesDirect := router.classes != nil && router.classes.direct && len(router.classes.nodes) == len(ovgNodes)
	var nodeClass []int32
	if !classesDirect && router.classes != nil && len(router.classes.nodes) == len(ovgNodes) && len(router.classes.nodeClass) == len(ovgNodes) {
		nodeClass = router.classes.nodeClass
	}
	classSlot := router.classSlot
	classRoutes := router.classRoutes
	var ovgEdges []*OVGEdge
	var crossedSlots []uint16
	crossingsTrackFlag := false
	if router.crossings != nil {
		ovgEdges = router.crossings.edges
		crossedSlots = router.crossings.crossedSlots
		crossingsTrackFlag = router.crossings.edgeFlags != nil
	}
	sgEdgesMatch := sg.edgeCount == len(ovgEdges)
	edgeFlags := router.edgeFlags
	overlapSlot := router.overlapSlot
	overlapRoutes := router.overlapRoutes
	hasOverlapSlot := len(overlapSlot) >= len(ovgEdges)

	// Hoist endpoint bounding boxes for branchless turn clearance checks.
	var srcX1, srcY1, srcX2, srcY2 float64
	var tgtX1, tgtY1, tgtX2, tgtY2 float64
	if !sourceOrTargetAncestor && gSource.TopLeft != nil && gTarget.TopLeft != nil {
		srcX1 = gSource.TopLeft.X
		srcY1 = gSource.TopLeft.Y
		srcX2 = srcX1 + gSource.Width
		srcY2 = srcY1 + gSource.Height
		tgtX1 = gTarget.TopLeft.X
		tgtY1 = gTarget.TopLeft.Y
		tgtX2 = tgtX1 + gTarget.Width
		tgtY2 = tgtY1 + gTarget.Height
	}

	// A* only changes the queue order. Keep the actual distances and both
	// predecessor axes exactly as in the distance-ordered search.

	// The endpoint charge depends only on the final port and already
	// routed edges. The bound and the actual last step must agree.
	targetCost := func(port *OVGNode, isPort bool) float64 {
		nextDistance := 1.0
		// To avoid overlapping duplicate edges, don't use the same target port as a duplicate edge
		if !allowDstPortSharing && duplicateTargetPortsUsed[*port.Point] {
			nextDistance = basicallyInfinity
		}
		// ClusterPortSharing Step 2b.
		// penalize not using the same target port if another node in the cluster already connects to that target
		if len(sharedClusterTargetPortsUsed) > 0 {
			if _, isShared := sharedClusterTargetPortsUsed[*port.Point]; !isShared {
				// If it takes more than 2 turns to get there, not worth sharing
				nextDistance += (2 * router.turnCost)
			}
		}
		if preferToFacingPorts {
			if _, is := toFacingPorts[*port.Point]; !is {
				nextDistance += nonFacingPortsCost
			}
		}

		if isPort && port.isPortOf(gTarget) {
			if !port.isCenterPortOf(gTarget) {
				nextDistance += router.nonCenterPortCost
			} else {
				if _, is := nodeIsCenterSymmetricalPort[port]; !is {
					nextDistance += 1
				}
			}
			if targetIsDiamond {
				if diamondOrientationReserved(diamondTargetReserved, port, gTarget) {
					nextDistance += math.Max(router.turnCost*2.5, 250.0)
				}
				isSharedEntry := diamondTargetSharedEntry != geo.NONE && port.hasPortDirection(gTarget, diamondTargetSharedEntry)
				if targetPortsUsed[*port.Point] && !sharedClusterTargetPortsUsed[*port.Point] && !isSharedEntry {
					nextDistance += router.turnCost * 2
				}
			} else if directedOrElasticPorts && !allowDstPortSharing && edgeHasTargetArrow &&
				targetPortsUsed[*port.Point] && !sharedClusterTargetPortsUsed[*port.Point] {
				nextDistance += math.Max(router.nonCenterPortCost*2, router.turnCost*2)
			}
		}
		return nextDistance
	}
	// Round the turn cost before adding it to the path length. A fused
	// multiply-add on arm64 can break a tie that holds on amd64 and Wasm.
	turnFloor := float64(router.turnCost * idealHitMultiplier)
	if nestedTurn.active {
		turnFloor = float64(router.turnCost * 0.75)
	}
	center := &sgNodes[targetIdx]
	bounds := portBounds{left: center.x, right: center.x, top: center.y, bottom: center.y, limit: sharedRouteCost}
	price := func(idx uint32) uint8 {
		n := &sgNodes[idx]
		bounds.include(n)
		port := ovgNodes[idx]
		isPort := n.flags&ovgNodeFlagPort != 0
		if _, blocked := blockedTargetPorts[*port.Point]; blocked && isPort && port.isPortOf(gTarget) {
			return turnHorizon
		}
		return turnUnits(targetCost(port, isPort), turnFloor)
	}
	marks, err := sg.turnsTo(targetIdx, &scratch.turns, work, price)
	if err != nil {
		return nil, 0, err
	}
retry:
	if router.touchedCount != 0 {
		// At most one retry. Reuse port preparation and retain the first
		// pass's charges against this search's work and cancellation guard.
		if err := work.reserveProduct(uint64(router.touchedCount), 3); err != nil {
			return nil, 0, err
		}
		router.resetSearchState()
		marks = nil
	}
	workFastLimit = work.fastLimit()

	// Initialize source state
	states[sourceIdx] = searchNodeState{
		verticalDistance:   math.Inf(1),
		horizontalDistance: math.Inf(1),
		verticalHop:        -1,
		horizontalHop:      -1,
		verticalEntry:      -1,
		horizontalEntry:    -1,
	}
	touchedBits[sourceIdx>>6] |= 1 << (uint(sourceIdx) & 63)
	router.touchedCount = 1

	pq := &scratch.queue
	pq.reset()

	// The source has no incoming span. Both axes would relax exactly
	// the same neighbors without a turn penalty, so seed it only once.
	if _, err := pq.push(0, sourceIdx, false, work); err != nil {
		return nil, 0, err
	}

	// For short routes the extra reverse search would cost more than
	// it saves. Trigger at most once, based only on the number of states
	// discovered, and only with indexed occupancy and a full work budget.
	barrierAt := 0
	// Sparse grids rarely force an extra crossing. Wait for roughly one
	// occupied point in twenty-eight. Use a minimum sample on small grids,
	// and cap the threshold since wires can cluster in a small region.
	minOccupied := min(1024, max(180, len(sgNodes)/28))
	if marks != nil && sgEdgesMatch && classesDirect && len(sgNodes) >= minBarrierNodes &&
		len(classRoutes) >= minOccupied && router.crossingCost >= turnFloor*1.5 && work.limit == maxRouteSearchWorkUnits {
		barrierAt = barrierThreshold
	}
	for !pq.empty() {
		if barrierAt != 0 && len(pq.heapIndex) >= barrierAt {
			barrierAt = 0
			var blocked uint64
			if !allowUnrelatedContainers && hasContainerMask {
				blocked = ^allowedContainerMask
			}
			occupied := func(slot int32) (bool, error) {
				routes := classRoutes[slot-1]
				if len(routes) == 0 {
					return false, nil
				}
				// One pass to collect the edges, and at most ten to
				// test sharing (see edgeCanOverlapEdgesGuarded).
				if err := work.reserveProduct(11, uint64(len(routes))); err != nil {
					return false, err
				}
				occupiedEdges = occupiedEdges[:0]
				for _, r := range routes {
					occupiedEdges = append(occupiedEdges, r.GEdge)
				}
				return !edgeCanOverlapEdges(gEdge, occupiedEdges, sourceClusterNodes, targetClusterNodes), nil
			}
			if err := scratch.barriers.build(sg, targetIdx, blocked, crossedSlots, classSlot, price, occupied, work); err != nil {
				return nil, 0, err
			}
			bounds.barriers = scratch.barriers.points
			if err := pq.reprice(states, sg, sourceIdx, targetIdx, &bounds, turnFloor, work); err != nil {
				return nil, 0, err
			}
			workFastLimit = work.fastLimit()
		}

		if work.used < workFastLimit {
			work.used++
		} else {
			if err := work.step(); err != nil {
				return nil, 0, err
			}
			workFastLimit = work.fastLimit()
		}
		// The heap contains lower bounds. Read actual path costs from states.
		leastNodeIdx, isFromHorizontal, _, err := pq.pop(work)
		if err != nil {
			if errors.Is(err, errRouteSearchWorkLimit) || isContextTermination(err) {
				return nil, 0, err
			}
			return nil, 0, invariant.New(
				fmt.Sprintf(
					"Path not found for '%s'. Error %v",
					gEdge.DebugID(),
					err,
				),
			)
		}

		leastState := &states[leastNodeIdx]
		leastDistance := leastState.verticalDistance
		if isFromHorizontal {
			leastDistance = leastState.horizontalDistance
		}
		if leastNodeIdx == sourceIdx {
			leastDistance = 0
		}
		if leastNodeIdx == targetIdx {
			arrival := leastState.verticalHop
			if isFromHorizontal {
				arrival = leastState.horizontalHop
			}
			if marks != nil && arrival&viaReturn != 0 {
				goto retry
			}
			var frontier *turnFrontier
			if marks != nil {
				minimum := math.Inf(1)
				if !pq.empty() {
					minimum = pq.items[1].priority
				}
				frontier = &turnFrontier{
					nodes: sgNodes, marks: marks, positions: pq.heapIndex,
					goal: leastDistance, minimum: minimum, floor: turnFloor, bounds: bounds,
				}
			}
			routeNodes, err := router.bestRoute(ctx, gSource, gTarget, source, target, ovgNodes, states, touchedBits, frontier)
			if err == errDistanceOrder {
				goto retry
			}
			if err != nil {
				return nil, 0, err
			}
			return routeNodes, leastDistance, nil
		}

		lastNodeIdx := leastState.verticalHop
		if isFromHorizontal {
			lastNodeIdx = leastState.horizontalHop
		}
		// A tied predecessor can change which immediate reversal is
		// forbidden. Permit both ways out of a disputed arrival and
		// propagate a tag on any costs that might be too low.
		// We can use a result only if both the target cost and the entire
		// traceback are independent of those optimistic arrivals.
		disputed := lastNodeIdx >= 0 && lastNodeIdx&(tiedReturn|viaReturn) != 0
		optimistic := disputed && lastNodeIdx&viaReturn != 0
		if lastNodeIdx >= 0 {
			lastNodeIdx &= hopIndex
		}
		leastIsSource := leastNodeIdx == sourceIdx

		// Reset occupiedEdges array for reuse
		occupiedEdges = occupiedEdges[:0]
		mixedFan := false
		if !leastIsSource {
			var pointRoutes []*Route
			if classesDirect {
				if slot := classSlot[leastNodeIdx]; slot != 0 {
					pointRoutes = classRoutes[slot-1]
				}
			} else if nodeClass != nil {
				if slot := classSlot[nodeClass[leastNodeIdx]]; slot != 0 {
					pointRoutes = classRoutes[slot-1]
				}
			} else {
				pointRoutes = router.routesAtNode(ovgNodes[leastNodeIdx])
			}
			for _, route := range pointRoutes {
				if work.used < workFastLimit {
					work.used++
				} else {
					if err := work.step(); err != nil {
						return nil, 0, err
					}
					workFastLimit = work.fastLimit()
				}
				mixedFan = mixedFan || mixesDirectedFans(gEdge, occupiedEdges, route.GEdge)
				occupiedEdges = append(occupiedEdges, route.GEdge)
			}
		}

		isOnNodeOfRoute := len(occupiedEdges) > 0
		areAllOccupiedRoutesShareable := true
		if isOnNodeOfRoute || !workHasDone {
			areAllOccupiedRoutesShareable, err = edgeCanOverlapEdgesGuarded(gEdge, occupiedEdges, sourceClusterNodes, targetClusterNodes, work)
			if err != nil {
				return nil, 0, err
			}
		}
		unshareableOccupiedCount := 0
		if isOnNodeOfRoute && !areAllOccupiedRoutesShareable {
			if len(occupiedEdges) == 1 {
				unshareableOccupiedCount = 1
			} else {
				for idx := range occupiedEdges {
					shareable, err := edgeCanOverlapEdgesGuarded(gEdge, occupiedEdges[idx:idx+1], sourceClusterNodes, targetClusterNodes, work)
					if err != nil {
						return nil, 0, err
					}
					if !shareable {
						unshareableOccupiedCount++
					}
				}
				if unshareableOccupiedCount == 0 {
					unshareableOccupiedCount = 1
				}
			}
		}

		boundaryChecked := false
		closeToTarget := false
		closeToSource := false
		leastSN := &sgNodes[leastNodeIdx]
		leastX := leastSN.x
		leastY := leastSN.y
		leastFlags := leastSN.flags
		leastCID := leastSN.containerID
		leastIsPort := leastFlags&ovgNodeFlagPort != 0
		canPayTurn := lastNodeIdx >= 0 && !leastIsSource && lastNodeIdx != sourceIdx

		var leastDistanceNode *OVGNode
		var sourcePort ovgPortMetadata
		atSourcePort := false
		if leastIsPort {
			leastDistanceNode = ovgNodes[leastNodeIdx]
			sourcePort, atSourcePort = leastDistanceNode.portMetadataFor(gSource)
		}

		edgeStart := leastSN.adjStart
		edgeEnd := leastSN.adjEnd
		for edgeCursor := edgeStart; edgeCursor < edgeEnd; edgeCursor++ {
			if work.used < workFastLimit {
				work.used++
			} else {
				if err := work.step(); err != nil {
					return nil, 0, err
				}
				workFastLimit = work.fastLimit()
			}
			adj := &adjEdges[edgeCursor]
			packed := adj.toIdxFlags
			adjIdx := int32(packed & ovgAdjIdxMask)
			if adjIdx == lastNodeIdx && !disputed {
				continue
			}

			adjFlags := uint8((packed >> ovgAdjFlagShift) & ovgAdjFlagMask)
			adjIsTarget := adjIdx == targetIdx
			if adjFlags&ovgNodeFlagCenter != 0 && !adjIsTarget {
				// Never traverse a non-target node's center (routing through an unrelated shape).
				continue
			}

			isHorizStep := packed&ovgAdjFlagHoriz != 0
			isVertStep := packed&ovgAdjFlagVert != 0
			if !adjIsTarget && !leastIsSource && !isVertStep && !isHorizStep {
				continue
			}

			if !allowUnrelatedContainers && hasContainerMask &&
				adjFlags&(ovgNodeFlagContainer|ovgNodeFlagPort) == ovgNodeFlagContainer &&
				!leastIsSource && !adjIsTarget &&
				(allowedContainerMask&(uint64(1)<<uint(sgNodes[adjIdx].containerID))) == 0 {
				continue
			}

			// A regular span starts at its length. Endpoint spans start at one,
			// and prohibited sharing can replace either cost with sharedRouteCost.
			// All other penalties only increase the result. Keep equal
			// bounds so that ties, even at interior bends, are detected.
			adjWord := adjIdx >> 6
			adjMask := uint64(1) << (uint(adjIdx) & 63)
			adjTouched := touchedBits[adjWord]&adjMask != 0
			if adjTouched {
				adjState := &states[adjIdx]
				best := adjState.verticalDistance
				if isHorizStep {
					best = adjState.horizontalDistance
				}
				minimumCost := adj.distance
				if leastIsSource || adjIsTarget {
					minimumCost = 1
				}
				if lower := leastDistance + min(minimumCost, sharedRouteCost); lower > best || (marks == nil && lower == best) {
					continue
				}
			}

			// Prevent exiting source port node at weird angles
			if atSourcePort {
				adjSN := &sgNodes[adjIdx]
				if !sourcePort.directions.allowsStep(leastX, leastY, adjSN.x, adjSN.y, overlap) {
					continue
				}
			}

			adjIsPort := adjFlags&ovgNodeFlagPort != 0
			var adjacentNode *OVGNode
			var targetPort ovgPortMetadata
			approachingTargetPort := false
			adjIsSourcePort := false
			if adjIsPort {
				adjacentNode = ovgNodes[adjIdx]
				targetPort, approachingTargetPort = adjacentNode.portMetadataFor(gTarget)
				adjIsSourcePort = adjacentNode.isPortOf(gSource)
			}
			if approachingTargetPort {
				if _, blocked := blockedTargetPorts[*adjacentNode.Point]; blocked {
					continue
				}
				adjSN := &sgNodes[adjIdx]
				// Check the step away from the target port in reverse.
				if !targetPort.directions.allowsStep(adjSN.x, adjSN.y, leastX, leastY, overlap) {
					continue
				}
			}

			entersUnrelatedContainer := false
			if adjFlags&ovgNodeFlagContainer != 0 && !leastIsSource && !adjIsTarget &&
				!adjIsSourcePort &&
				!approachingTargetPort {
				if hasContainerMask {
					if (allowedContainerMask & (uint64(1) << uint(sgNodes[adjIdx].containerID))) == 0 {
						if !allowUnrelatedContainers {
							continue
						}
						entersUnrelatedContainer = true
					}
				} else {
					if adjacentNode == nil {
						adjacentNode = ovgNodes[adjIdx]
					}
					// Cannot go through a container unless the target or source is a descendant of that container (or is that container)
					if adjacentNode.Container != nil && !slices.Contains(allowedContainers, adjacentNode.Container) {
						exempt := false
						if hasFixedOverlaps {
							if _, in := fixedOverlaps[adjacentNode.Container]; in {
								exempt = adjacentNode.Container.DoesOverlapExact(gSource) || adjacentNode.Container.DoesOverlapExact(gTarget)
							}
						}
						if !exempt {
							if !allowUnrelatedContainers {
								continue
							}
							entersUnrelatedContainer = true
						}
					}
				}
			}

			if adjIsSourcePort {
				if _, blocked := blockedSourcePorts[*adjacentNode.Point]; blocked {
					continue
				}
			}

			var nextDistance float64
			if leastIsSource {
				if adjacentNode == nil {
					adjacentNode = ovgNodes[adjIdx]
				}
				nextDistance = 1
				// To avoid overlapping duplicate edges, avoid using the same source port as a duplicate edge
				if !allowSrcPortSharing && duplicateSourcePortsUsed[*adjacentNode.Point] {
					nextDistance = basicallyInfinity
				}
				// ClusterPortSharing Step 2a.
				// penalize not using the same source port if another node in the cluster already connects to that source
				if len(sharedClusterSourcePortsUsed) > 0 {
					if _, isShared := sharedClusterSourcePortsUsed[*adjacentNode.Point]; !isShared {
						// If it takes more than 2 turns to get there, not worth sharing
						nextDistance += (2 * router.turnCost)
					}
				}
				if preferFromFacingPorts {
					if _, is := fromFacingPorts[*adjacentNode.Point]; !is {
						nextDistance += nonFacingPortsCost
					}
				}

				// Looks nicer when arrows come out of center ports
				if !adjacentNode.isCenterPortOf(gSource) {
					nextDistance += router.nonCenterPortCost
				} else {
					// Looks even slightly nicer when it comes out a port that has an edge going through the symmetrical port
					if _, is := nodeIsCenterSymmetricalPort[adjacentNode]; !is {
						// Only prefer it all else being equal
						nextDistance += 1
					}
				}
				if sourceIsDiamond {
					if sourcePortsUsed[*adjacentNode.Point] && !sharedClusterSourcePortsUsed[*adjacentNode.Point] {
						nextDistance += router.turnCost * 2
					}
					if hasDiamondPreferredSourceCorner {
						if !adjacentNode.hasPortDirection(gSource, diamondPreferredSourceCorner) {
							nextDistance += math.Max(router.turnCost*1.5, 200.0)
						}
					} else if len(diamondMirroredSourcePorts) > 0 {
						if _, isMirror := diamondMirroredSourcePorts[adjacentNode]; !isMirror {
							nextDistance += router.turnCost * 0.5
						}
					}
				} else if elasticMultiPorts && !allowSrcPortSharing && edgeHasSourceArrow &&
					sourcePortsUsed[*adjacentNode.Point] && !sharedClusterSourcePortsUsed[*adjacentNode.Point] {
					nextDistance += math.Max(router.nonCenterPortCost*2, router.turnCost*2)
				}
			} else {
				nextDistance = adj.distance
			}

			if entersUnrelatedContainer {
				if leastDistanceNode == nil {
					leastDistanceNode = ovgNodes[leastNodeIdx]
				}
				if adjacentNode == nil {
					adjacentNode = ovgNodes[adjIdx]
				}
				if leastDistanceNode.Container != adjacentNode.Container &&
					(leastDistanceNode.Container == nil || leastDistanceNode.Container.Container != adjacentNode.Container) {
					nextDistance += math.Max(router.crossingCost*4, router.turnCost*8)
				} else {
					nextDistance += router.turnCost
				}
			}

			// Cannot go outside a container if both the source and target are inside that container
			// but for nested going to parent, there may not be enough paths otherwise, so we allow that
			if sameSourceTargetContainer {
				if hasContainerMask {
					adjCID := sgNodes[adjIdx].containerID
					if adjCID != sourceCID && leastCID != adjCID {
						nextDistance += router.turnCost * 4
					}
				} else {
					if leastDistanceNode == nil {
						leastDistanceNode = ovgNodes[leastNodeIdx]
					}
					if adjacentNode == nil {
						adjacentNode = ovgNodes[adjIdx]
					}
					if adjacentNode.Container == nil || adjacentNode.Container != sourceContainer {
						// Note: penalty is if adjacent is outside the source container, and the edge from least distance to adjacent enters a different container
						if leastDistanceNode.Container != adjacentNode.Container {
							nextDistance += router.turnCost * 4
						}
					}
				}
			}

			// Penalize routing between ports of the same node
			if leastIsPort && adjIsPort && leastDistanceNode.sharesPortOwner(adjacentNode) {
				nextDistance += router.turnCost * 4
			}

			// Resolve dense edge slot once from CSR (fallback only for non-OVG edges).
			eSlot := -1
			if sgEdgesMatch {
				eSlot = int(adj.edgeIdx)
			} else if len(ovgEdges) > 0 {
				if leastDistanceNode == nil {
					leastDistanceNode = ovgNodes[leastNodeIdx]
				}
				e := leastDistanceNode.Edges[edgeCursor-edgeStart]
				if idx := int(e.index); idx >= 0 && idx < len(ovgEdges) && ovgEdges[idx] == e {
					eSlot = idx
				}
			}

			// APPLY SPECIAL WEIGHTS --------------
			if adjIsTarget {
				if leastDistanceNode == nil {
					leastDistanceNode = ovgNodes[leastNodeIdx]
				}
				nextDistance = targetCost(leastDistanceNode, leastIsPort)
			} else {
				isProhibitedSharing := false

				var eFlag uint8
				if eSlot >= 0 {
					eFlag = edgeFlags[eSlot]
				}

				if !leastIsSource {
					var routes []*Route
					if eSlot >= 0 {
						if eFlag&routeEdgeOverlapped != 0 {
							if hasOverlapSlot {
								if oIdx := overlapSlot[eSlot]; oIdx != 0 {
									routes = overlapRoutes[oIdx-1]
								}
							} else {
								routes = router.overlappingRoutes[ovgEdges[eSlot]]
							}
						}
					} else {
						if leastDistanceNode == nil {
							leastDistanceNode = ovgNodes[leastNodeIdx]
						}
						routes = router.overlappingRoutes[leastDistanceNode.Edges[edgeCursor-edgeStart]]
					}
					if len(routes) > 0 {
						overlappingEdges = overlappingEdges[:0]
						for _, route := range routes {
							if work.used < workFastLimit {
								work.used++
							} else {
								if err := work.step(); err != nil {
									return nil, 0, err
								}
								workFastLimit = work.fastLimit()
							}
							overlappingEdges = append(overlappingEdges, route.GEdge)
						}
						canOverlap, err := edgeCanOverlapEdgesGuarded(gEdge, overlappingEdges, sourceClusterNodes, targetClusterNodes, work)
						if err != nil {
							return nil, 0, err
						}
						if canOverlap && directedFacePorts {
							if prohibitDirectedSharedTrunk {
								canOverlap = false
							} else if directedScopeHasFlow {
								for _, other := range overlappingEdges {
									if other.To == gEdge.To && other.From != gEdge.From &&
										(gEdge.Label != nil || other.Label != nil) {
										canOverlap = false
										break
									}
								}
							}
						}
						// Only a shareable edge needs the more expensive geometric checks.
						isProhibitedSharing = !canOverlap
						if canOverlap && (edgeIsDirected || adjFlags&ovgNodeFlagTunnel != 0) {
							adjSN := &sgNodes[adjIdx]
							isProhibitedSharing, err = router.routesBlockTraversalCoords(
								routes, leastNodeIdx, adjIdx, leastX, leastY, adjSN.x, adjSN.y,
								adjFlags&ovgNodeFlagTunnel != 0, ovgNodes, edgeIsDirected,
							)
							if err != nil {
								return nil, 0, err
							}
						}
					} else if !workHasDone {
						overlappingEdges = overlappingEdges[:0]
						if _, err := edgeCanOverlapEdgesGuarded(gEdge, overlappingEdges, sourceClusterNodes, targetClusterNodes, work); err != nil {
							return nil, 0, err
						}
					}
				}

				if !isProhibitedSharing && !isOnNodeOfRoute && !leastIsSource {
					var nearby bool
					if eSlot >= 0 {
						nearby = eFlag&routeEdgeNearby != 0
					} else {
						if leastDistanceNode == nil {
							leastDistanceNode = ovgNodes[leastNodeIdx]
						}
						_, nearby = router.hasNearbyEdge[leastDistanceNode.Edges[edgeCursor-edgeStart]]
					}
					if nearby {
						var adjHasRoute bool
						if classesDirect {
							adjHasRoute = classSlot[adjIdx] != 0
						} else if nodeClass != nil {
							adjHasRoute = classSlot[nodeClass[adjIdx]] != 0
						} else {
							if adjacentNode == nil {
								adjacentNode = ovgNodes[adjIdx]
							}
							adjHasRoute = len(router.routesAtNode(adjacentNode)) > 0
						}
						if !adjHasRoute {
							isProhibitedSharing = true
						}
					}
				}

				if isProhibitedSharing {
					nextDistance = sharedRouteCost
				} else {
					crossings := 0
					// There's two disjoint cases of crossing:
					// 1. Passing through unshareable route(s) at leastDistanceNode
					// 2. Crossing perpendicular route segment(s) in the open interior of e

					// Case 1: charge every unshareable route occupying leastDistanceNode
					// (without suppressing adjacent parallel tracks where adjacentNode
					// also lies on another route).
					if !leastIsSource && unshareableOccupiedCount > 0 {
						crossings += unshareableOccupiedCount
					}

					// Case 2: add all mid-span crossings along e (ovgCrossingIndex
					// excludes segments sharing a vertex with e, so this is disjoint
					// from Case 1).
					if !leastIsSource {
						if work.used < workFastLimit {
							work.used++
						} else {
							if err := work.step(); err != nil {
								return nil, 0, err
							}
							workFastLimit = work.fastLimit()
						}
						if eSlot >= 0 {
							if !crossingsTrackFlag || eFlag&routeEdgeCrossed != 0 {
								crossings += int(crossedSlots[eSlot])
							}
						} else {
							if leastDistanceNode == nil {
								leastDistanceNode = ovgNodes[leastNodeIdx]
							}
							crossings += int(router.crossings.crossedOther[leastDistanceNode.Edges[edgeCursor-edgeStart]])
						}
					}

					if crossings > 0 {
						nextDistance += float64(crossings) * router.crossingCost
					}
				}
			}

			// Check intersection with positioned labels (avoiding allocation)
			if hasPositionedLabels {
				adjSN := &sgNodes[adjIdx]
				adjX, adjY := adjSN.x, adjSN.y
				minX, maxX := leastX, adjX
				if minX > maxX {
					minX, maxX = maxX, minX
				}
				minY, maxY := leastY, adjY
				if minY > maxY {
					minY, maxY = maxY, minY
				}
				if !hasValidLabelBox || maxX < uLeft || uRight < minX || maxY < uTop || uBottom < minY {
					nLbl := uint64(len(labelBounds))
					if workFastLimit >= nLbl && work.used <= workFastLimit-nLbl {
						work.used += nLbl
					} else {
						if err := work.stepN(int(nLbl)); err != nil {
							return nil, 0, err
						}
						workFastLimit = work.fastLimit()
					}
				} else if !isVertStep && !isHorizStep {
					var e *OVGEdge
					if eSlot >= 0 {
						e = ovgEdges[eSlot]
					} else {
						if leastDistanceNode == nil {
							leastDistanceNode = ovgNodes[leastNodeIdx]
						}
						e = leastDistanceNode.Edges[edgeCursor-edgeStart]
					}
					for i := range router.positionedLabels {
						if work.used < workFastLimit {
							work.used++
						} else {
							if err := work.step(); err != nil {
								return nil, 0, err
							}
							workFastLimit = work.fastLimit()
						}
						if segmentIntersectsBox(e.From.Point, e.To.Point, &router.positionedLabels[i].Box) {
							nextDistance += basicallyInfinity
							break
						}
					}
				} else {
					for i := range labelBounds {
						if work.used < workFastLimit {
							work.used++
						} else {
							if err := work.step(); err != nil {
								return nil, 0, err
							}
							workFastLimit = work.fastLimit()
						}
						b := &labelBounds[i]
						if b.valid && segmentIntersectsBoxBounds(leastX, leastY, adjX, adjY, b.left, b.top, b.right, b.bottom) {
							nextDistance += basicallyInfinity
							break
						}
					}
				}
			}

			// Charge the actual obstacle comparisons or a cache lookup,
			// plus the checks against this edge's endpoints.
			if nodeLabelBoxCount > 0 {
				var e *OVGEdge
				if eSlot >= 0 {
					e = ovgEdges[eSlot]
				} else {
					if leastDistanceNode == nil {
						leastDistanceNode = ovgNodes[leastNodeIdx]
					}
					e = leastDistanceNode.Edges[edgeCursor-edgeStart]
				}
				hits, comparisons := router.labelBoxes.hitsFor(e)
				if err := work.stepN(comparisons + len(hits)); err != nil {
					return nil, 0, err
				}
				for _, hit := range hits {
					if router.labelBoxes.appliesTo(int(hit), gEdge) {
						if router.labelBoxes.ownerEdges[hit] != nil {
							nextDistance += edgeLabelBoxHitCost
						} else if avoidLabels {
							box := router.labelBoxes.boxes[hit]
							nextDistance += labelBoxHitCost + box.Width + box.Height + 200.0
						} else if router.labelBoxes.isContainerInsideTitle(int(hit)) {
							box := router.labelBoxes.boxes[hit]
							nextDistance += router.containerInsideTitleHitCost(box)
						} else {
							nextDistance += labelBoxHitCost
						}
					}
				}
			}

			// Handle arrow labels
			if atSourcePort && hasSourceArrowLabel {
				if adjacentNode == nil {
					adjacentNode = ovgNodes[adjIdx]
				}
				routePoints[0] = leastDistanceNode.Point
				routePoints[1] = adjacentNode.Point
				al := labeling.PositionArrowheadLabel(gEdge, false, routePoints[:])
				labelCost, err := positionedArrowheadLabelCostGuarded(*al, nonAncestors, router.positionedLabels, router.routes, nil, work)
				if err != nil {
					return nil, 0, err
				}
				nextDistance += labelCost
			}
			if approachingTargetPort && hasTargetArrowLabel {
				if leastDistanceNode == nil {
					leastDistanceNode = ovgNodes[leastNodeIdx]
				}
				routePoints[0] = leastDistanceNode.Point
				routePoints[1] = adjacentNode.Point
				al := labeling.PositionArrowheadLabel(gEdge, true, routePoints[:])
				labelCost, err := positionedArrowheadLabelCostGuarded(*al, nonAncestors, router.positionedLabels, router.routes, nil, work)
				if err != nil {
					return nil, 0, err
				}
				nextDistance += labelCost
			}

			// Don't count coming from source or heading to target as turns
			if canPayTurn && !adjIsTarget {
				turns := (!isFromHorizontal && !isVertStep) ||
					(isFromHorizontal && !isHorizStep)
				if turns {
					if mixedFan && areAllOccupiedRoutesShareable {
						nextDistance += router.crossingCost
					}
					// Knock off a few points for turning at an ideal axis
					penalty := router.turnCost
					if nestedTurn.active {
						penalty = float64(router.turnCost * nestedTurn.turnMultiplierCoords(leastX, leastY))
					} else if numIdealAxes > 0 {
						adjSN := &sgNodes[adjIdx]
						adjX, adjY := adjSN.x, adjSN.y
						if work.used < workFastLimit {
							work.used++
						} else {
							if err := work.step(); err != nil {
								return nil, 0, err
							}
							workFastLimit = work.fastLimit()
						}
						axis0Coord := adjY
						if idealAxis0IsX {
							axis0Coord = adjX
						}
						if math.Abs(axis0Coord-idealAxis0Val) <= idealTurnAxisTolerance {
							penalty = turnFloor
						} else if numIdealAxes > 1 {
							if work.used < workFastLimit {
								work.used++
							} else {
								if err := work.step(); err != nil {
									return nil, 0, err
								}
								workFastLimit = work.fastLimit()
							}
							axis1Coord := adjY
							if idealAxis1IsX {
								axis1Coord = adjX
							}
							if math.Abs(axis1Coord-idealAxis1Val) <= idealTurnAxisTolerance {
								penalty = turnFloor
							}
						}
					}
					nextDistance += penalty
					// Not allowed to turn too close to the target, looks ugly
					// but you gotta do what you gotta do for weird situations like child routing to container
					if !sourceOrTargetAncestor {
						if !boundaryChecked {
							boundaryChecked = true
							closeToTarget = pointWithinBoxClearance(leastX, leastY, tgtX1, tgtY1, tgtX2, tgtY2, turnEndpointClearance)
							closeToSource = pointWithinBoxClearance(leastX, leastY, srcX1, srcY1, srcX2, srcY2, turnEndpointClearance)
						}
						// Don't turn across a grid arrowhead. A port can have
						// an unobstructed line with too little room for the marker.
						if closeToTarget {
							if gTarget.GridCell && edgeHasTargetArrow && turnsIntoGridArrow(leastX, leastY, tgtX1, tgtY1, tgtX2, tgtY2, targetLength, isHorizStep) {
								continue
							}
							nextDistance += router.turnCost
						}
						if closeToSource {
							if gSource.GridCell && edgeHasSourceArrow && turnsIntoGridArrow(leastX, leastY, srcX1, srcY1, srcX2, srcY2, sourceLength, isFromHorizontal) {
								continue
							}
							nextDistance += router.turnCost
						}
					}
				}
			}

			// All else being equal, penalize taking routes that are too close to nodes
			if adjFlags&ovgNodeFlagNearPort != 0 && !leastIsSource && !adjIsTarget {
				if adjacentNode == nil {
					adjacentNode = ovgNodes[adjIdx]
				}
				if adjacentNode.isNearPortOf(gSource) {
					nextDistance += nodeProximityPenalty
				} else if adjacentNode.isNearPortOf(gTarget) {
					nextDistance += nodeProximityPenalty
				}
			}

			maybeNewDistance := leastDistance + nextDistance
			adjState := &states[adjIdx]

			// Initialize node state on first visit in this search
			if !adjTouched {
				*adjState = searchNodeState{
					verticalDistance:   math.Inf(1),
					horizontalDistance: math.Inf(1),
					verticalHop:        -1,
					horizontalHop:      -1,
					verticalEntry:      -1,
					horizontalEntry:    -1,
				}
				touchedBits[adjWord] |= adjMask
				router.touchedCount++
			}

			// A better arrival changes nothing at the old predecessor.
			// Each finite predecessor state has its own queue entry or
			// has already been expanded; an infinite one cannot improve a path.
			distance, hop, entry := &adjState.verticalDistance, &adjState.verticalHop, &adjState.verticalEntry
			if isHorizStep {
				distance, hop, entry = &adjState.horizontalDistance, &adjState.horizontalHop, &adjState.horizontalEntry
			}
			if !(maybeNewDistance < *distance) {
				// Equal arrivals from different neighbors depend on queue
				// order. A later improvement clears the flag with the old hop.
				if marks != nil && maybeNewDistance == *distance && *hop >= 0 && *hop&hopIndex != leastNodeIdx {
					// A tie discovered after expansion cannot be tagged
					// retroactively. Direct arrivals from the source also
					// carry the special first-turn exemption.
					if pq.heapIndex[*entry] < 1 || *hop&hopIndex == sourceIdx || leastIsSource {
						goto retry
					}
					// A reversal cannot help if both predecessors have already
					// been reached more cheaply on this axis without relying on
					// another disputed reversal.
					prior := &states[*hop&hopIndex]
					a, b := prior.verticalDistance, leastState.verticalDistance
					pa, pb := prior.verticalHop, leastState.verticalHop
					if isHorizStep {
						a, b = prior.horizontalDistance, leastState.horizontalDistance
						pa, pb = prior.horizontalHop, leastState.horizontalHop
					}
					if a >= *distance || b >= *distance || (pa|pb)&viaReturn != 0 {
						*hop |= tiedReturn
					}
					*hop |= tiedHop
				}
				continue
			}
			priority := maybeNewDistance
			if marks != nil && adjIsTarget {
				// Before stopping, settle nearby alternatives that could
				// affect traceback. Usually only the turn discount matters.
				// Above the sharing threshold, even a full bend can be
				// ignored. This monotone delay affects both target axes
				// alike, never the distances returned to the caller. The
				// frontier still checks every choice and retries on doubt.
				slack := turnFloor
				if maybeNewDistance < basicallyInfinity {
					slack = min(slack, router.turnCost-turnFloor)
				}
				priority += slack + geo.PRECISION
			} else if marks != nil {
				n := &sgNodes[adjIdx]
				priority = turnPriority(maybeNewDistance, turnFloor, marks, n, isHorizStep, leastIsSource) + bounds.distance(n)
				if bounds.barriers != nil {
					priority = bounds.refine(priority, maybeNewDistance, n, adjIdx, isHorizStep, leastIsSource, turnFloor)
				}
			}
			if *entry < 0 {
				*entry, err = pq.push(priority, adjIdx, isHorizStep, work)
			} else {
				// A cheaper arrival at a port may lose the free first turn.
				// Rounding can also map two actual costs to the same priority.
				pos := pq.heapIndex[*entry]
				if marks != nil && (pos < 1 || priority > pq.items[pos].priority) {
					goto retry
				}
				if pos < 1 || priority != pq.items[pos].priority {
					err = pq.decrease(*entry, priority, work)
				}
			}
			if err != nil {
				return nil, 0, err
			}
			// Only the same axis can reverse a tied arrival. After such
			// a reversal every further improvement is optimistic until
			// replaced by a cheaper independent path.
			nextHop := leastNodeIdx
			if optimistic || disputed && !adjIsTarget && isHorizStep == isFromHorizontal {
				if *hop >= 0 && *hop&hopIndex == sourceIdx {
					// Replacing the direct arrival could lose a free turn.
					goto retry
				}
				nextHop |= viaReturn
			}
			*distance, *hop = maybeNewDistance, nextHop
		}
	}

	return nil, 0, fmt.Errorf("path not found for '%s'. Queue is empty", gEdge.DebugID())
}

func (router *ovgEdgeRouter) routesBlockTraversal(routes []*Route, from, to *OVGNode, directed bool) (bool, error) {
	if !directed && !to.IsTunnel {
		return false, nil
	}
	return router.routesBlockTraversalNodes(routes, from, to, from.X, from.Y, to.X, to.Y, to.IsTunnel, directed)
}

func (router *ovgEdgeRouter) routesBlockTraversalCoords(
	routes []*Route,
	fromIdx, toIdx int32,
	fromX, fromY, toX, toY float64,
	toIsTunnel bool,
	ovgNodes []*OVGNode,
	directed bool,
) (bool, error) {
	var from, to *OVGNode
	if toIsTunnel {
		from = ovgNodes[fromIdx]
		to = ovgNodes[toIdx]
	}
	return router.routesBlockTraversalNodes(routes, from, to, fromX, fromY, toX, toY, toIsTunnel, directed)
}

func (router *ovgEdgeRouter) routesBlockTraversalNodes(
	routes []*Route,
	from, to *OVGNode,
	fromX, fromY, toX, toY float64,
	toIsTunnel bool,
	directed bool,
) (bool, error) {
	work := router.work
	workFastLimit := work.fastLimit()
	for _, route := range routes {
		if work.used < workFastLimit {
			work.used++
		} else {
			if err := work.step(); err != nil {
				return false, err
			}
			workFastLimit = work.fastLimit()
		}
		if directed && route.GEdge.IsDirected() {
			opposing, err := router.hasOpposingSegmentCoords(route, fromX, fromY, toX, toY)
			if err != nil || opposing {
				return opposing, err
			}
			workFastLimit = work.fastLimit()
		}
		if toIsTunnel {
			if err := work.add(uint64(len(route.OVGNodes))); err != nil {
				return false, err
			}
			workFastLimit = work.fastLimit()
			if route.isEntireColinear(from, to) {
				return true, nil
			}
		}
	}
	return false, nil
}

// If two non-diagonal nodes are below (MinRouteNodeClearance+1) * 2 from each other and connected, there won't be a direct path, and it'll take a roundabout path which can block other paths.
// To alleviate this, we directly connect fromFacingPort to toFacingPort, no need to search
func (router *ovgEdgeRouter) quickRoute(ctx context.Context, gEdge *layoutgraph.Edge, overlap bool, fromOrientation geo.Orientation) ([]*OVGNode, float64, error) {
	if err := router.bindWork(ctx); err != nil {
		return nil, 0, err
	}
	if err := checkEdgeRoutingCanceled(ctx); err != nil {
		return nil, 0, err
	}
	g := router.ovg
	originalGraph := router.graph
	gSource := gEdge.From
	gTarget := gEdge.To
	source := g.Centers[gSource]
	target := g.Centers[gTarget]
	// The shortcut considers every facing port. A column-bound SQL edge
	// must use the specified row even when another port is directly across.
	// Diamonds keep orthogonal corner routes rather than slanted straight-line
	// shortcuts when slightly off-center from a nearby neighbor.
	if isDiamondNode(gSource) || isDiamondNode(gTarget) {
		return nil, 0, nil
	}
	if !gEdge.HasTableColumn() && !overlap && !fromOrientation.IsDiagonal() && gSource.DistanceTo(gTarget, true) < 2*(layoutgraph.MinRouteNodeClearance+1) && (gSource.DistanceTo(gTarget, true) > layoutgraph.MinArrowheadClearance) {
		edges, err := router.materializedRoutedEdges()
		if err != nil {
			return nil, 0, err
		}
		if err := checkEdgeRoutingCanceled(ctx); err != nil {
			return nil, 0, err
		}
		sourcePort, targetPort, lineCost, err := routeLineGuarded(originalGraph, gEdge, edges, nil, router.work)

		if err == nil {
			return []*OVGNode{
				source,
				NewOVGNode(sourcePort),
				NewOVGNode(targetPort),
				target,
			}, lineCost, nil
		}
		if isContextTermination(err) {
			return nil, 0, err
		}
	}
	return nil, 0, nil
}

func (router *ovgEdgeRouter) isUndesirableClusterArrangement(gSource, gTarget *layoutgraph.Node) bool {
	// If the cluster nodes are in a bad arrangement for the gSource->gTarget edge, e.g. c1 and c2 to t
	// then they should not be treated as clusters for the purposes of route searching
	// NOTE that this will only take effect if cluster optimizing is included as a prior stage
	//
	// ┌──────────┐
	// │    c1    │
	// │          │
	// └──────────┘
	//
	// ┌──────────┐
	// │   c2     │
	// │          │
	// └──────────┘
	//
	//    ┌───┐
	//    │   │
	//    │t  │
	//    └───┘
	if gSource.Cluster != nil {
		if !clusterHasDesirableArrangementTo(gSource.Cluster, gTarget) {
			return true
		}
	}
	if gTarget.Cluster != nil {
		if !clusterHasDesirableArrangementTo(gTarget.Cluster, gSource) {
			return true
		}
	}
	return false
}

func clusterHasDesirableArrangementTo(cluster *layoutgraph.Cluster, node *layoutgraph.Node) bool {
	bounds := cluster.Vessel
	if !cluster.IsActive() {
		// The vessel may be out of sync after cluster placement. Cluster nodes
		// remain arranged in visual order, so their first and last boxes define
		// the same routing extent used by the original implementation.
		topLeft := cluster.Nodes[0].TopLeft.Copy()
		last := cluster.Nodes[len(cluster.Nodes)-1]
		bottomRight := last.TopLeft.Copy()
		bottomRight.X += last.Width
		bottomRight.Y += last.Height
		bounds = &layoutgraph.Node{Box: geo.Box{
			TopLeft: topLeft,
			Width:   bottomRight.X - topLeft.X,
			Height:  bottomRight.Y - topLeft.Y,
		}}
	}
	switch bounds.Orientation(node) {
	case geo.Top, geo.Bottom:
		return cluster.Arrangement == layoutgraph.Row
	case geo.Left, geo.Right:
		return cluster.Arrangement == layoutgraph.Column
	default:
		return false
	}
}

// bestRoute finds the lowest-cost route to target, choosing between vertical
// and horizontal hops.
func (router *ovgEdgeRouter) bestRoute(
	ctx context.Context,
	gSource, gTarget *layoutgraph.Node,
	source, target *OVGNode,
	ovgNodes []*OVGNode,
	states []searchNodeState,
	touchedBits []uint64,
	frontier *turnFrontier,
) ([]*OVGNode, error) {
	if err := router.bindWork(ctx); err != nil {
		return nil, err
	}
	sequence := make([]*OVGNode, 0, 16)

	idealAxesBuf, numIdealAxes := idealTurnAxesFixed(gSource, gTarget)
	idealTurnAxes := idealAxesBuf[:numIdealAxes]

	curr := target
	var prev *OVGNode
	var next *OVGNode
	// Every predecessor in the search and the target were touched.
	// This traceback is the last use of the bitset, including on a
	// distance-order retry, which clears it before starting over.
	for curr != nil {
		if err := router.work.step(); err != nil {
			return nil, err
		}
		word, bit := &touchedBits[curr.Index>>6], uint64(1)<<(uint(curr.Index)&63)
		if *word&bit == 0 {
			break // Already visited on this path.
		}
		*word &^= bit
		sequence = append(sequence, curr)

		var isHorizontal bool
		entry := &states[curr.Index]
		verticalDistance := entry.verticalDistance
		horizontalDistance := entry.horizontalDistance
		var vHop, hHop *OVGNode
		if entry.verticalHop >= 0 {
			vHop = ovgNodes[entry.verticalHop&hopIndex]
		}
		if entry.horizontalHop >= 0 {
			hHop = ovgNodes[entry.horizontalHop&hopIndex]
		}
		if vHop != nil && hHop != nil {
			if verticalDistance < horizontalDistance {
				next = vHop
				isHorizontal = false
			} else {
				next = hHop
				isHorizontal = true
			}
		} else if vHop != nil {
			next = vHop
			isHorizontal = false
		} else {
			next = hHop
			isHorizontal = true
		}

		// Because the cost of a turn is baked into the node (node T) it turns into, and not the intersection (node I)
		// When another route comes in without a turn, it'll set lower weights from node T onwards, erasing the cost of turn,
		// But node I is not changed, and the best route would still be the one with the turn
		// So we reintroduce the cost to node I here. That way, we only turn if the cost of it PLUS the turn is better than the route without the turn
		// If next is source, we're at a port and disregard the turn
		if (prev != nil) && (next != nil) && (next != source) {
			// If the next one leads to a turn ...
			if ((prev.Point.X == curr.Point.X) && isHorizontal) ||
				((prev.Point.Y == curr.Point.Y) && !isHorizontal) {
				var alternativeDistance float64
				var alternative *OVGNode
				multiplier := 1.0
				if router.activeNestedTurn.active {
					multiplier = router.activeNestedTurn.turnMultiplier(curr.Point)
				} else {
					for _, idealTurnAxis := range idealTurnAxes {
						if err := router.work.step(); err != nil {
							return nil, err
						}
						if idealTurnAxis.isX {
							if math.Abs(curr.Point.X-idealTurnAxis.val) <= idealTurnAxisTolerance {
								multiplier = idealTurnMultiplier
								break
							}
						} else {
							if math.Abs(curr.Point.Y-idealTurnAxis.val) <= idealTurnAxisTolerance {
								multiplier = idealTurnMultiplier
								break
							}
						}
					}
					if multiplier != 1.0 {
						if gSource.Cluster != nil && (gSource.Cluster.Arrangement == gSource.Cluster.DesiredArrangement) && len(gSource.Cluster.Nodes)%2 == 0 {
							multiplier = idealTurnEvenClusterMultiplier
						}
					}
				}
				// Charge the same separately rounded penalty as the forward search.
				penalty := float64(router.turnCost * multiplier)
				if isHorizontal && geo.PrecisionCompare(horizontalDistance+penalty, verticalDistance, geo.PRECISION) > 0 {
					// Then we should use the other direction
					alternativeDistance = verticalDistance
					alternative = vHop
				}
				if !isHorizontal && geo.PrecisionCompare(verticalDistance+penalty, horizontalDistance, geo.PRECISION) > 0 {
					alternativeDistance = horizontalDistance
					alternative = hHop
				}
				// If alternative is basically infinity, it'll cycle
				if alternative != nil && alternativeDistance < basicallyInfinity {
					next = alternative
				}
			}
		}

		// Traceback only cares about ties on its chosen path. Off-path
		// ties are common on symmetric grids.
		if next != nil && (next == vHop && entry.verticalHop&(tiedHop|viaReturn) != 0 ||
			next == hHop && entry.horizontalHop&(tiedHop|viaReturn) != 0) {
			return nil, errDistanceOrder
		}
		if frontier != nil && prev != nil && next != nil &&
			frontier.uncertain(curr, prev, entry, next == hHop, next == source, router.turnCost) {
			return nil, errDistanceOrder
		}
		prev = curr
		curr = next
	}
	for left, right := 0, len(sequence)-1; left < right; left, right = left+1, right-1 {
		if err := router.work.step(); err != nil {
			return nil, err
		}
		sequence[left], sequence[right] = sequence[right], sequence[left]
	}
	return sequence, nil
}

/*
	OVG routes only overlap if both OVG nodes share the same route.

n1
|
|
n2----n3

As all routes are either vertical or horizontal, there is no overlap between n1 and n3 because they can't share a route.
In this case, checking for overlaps is just a check for shared routes of start and end (set intersection).

However, the example below, breaks the assumption above.
Assuming t1 and t2 are tunnel nodes they generate an overlap with n1-n2 that is not a simple
set intersection operation. In this case, we need to check for all vertical edges at the same X.

t1
|
|
n1
|
n2
|
|
t2
*/
func (router *ovgEdgeRouter) findOverlappingRoutes(start, end *OVGNode, buf []OVGEdge) ([]*Route, error) {
	var overlappingRoutes []*Route
	var routeSet map[*Route]struct{}

	// find all overlapping edges
	overlaps, err := router.edgeSet.appendOverlaps(buf[:0], NewOVGEdge(start, end), router.work)
	if err != nil {
		return nil, err
	}
	for _, overlapping := range overlaps {
		if err := router.work.step(); err != nil {
			return nil, err
		}
		for _, rf := range router.routesAtNode(overlapping.From) {
			if err := router.work.step(); err != nil {
				return nil, err
			}
			for _, rt := range router.routesAtNode(overlapping.To) {
				if err := router.work.step(); err != nil {
					return nil, err
				}
				if rt != rf {
					continue
				}
				// Most candidates share no route or a single route.
				// Pay for a set only on crowded segments.
				if routeSet == nil {
					if slices.Contains(overlappingRoutes, rt) {
						continue
					}
					if len(overlappingRoutes) == 8 {
						routeSet = make(map[*Route]struct{}, len(overlappingRoutes)+1)
						for _, old := range overlappingRoutes {
							routeSet[old] = struct{}{}
						}
					}
				}
				if routeSet != nil {
					if _, found := routeSet[rt]; found {
						continue
					}
					routeSet[rt] = struct{}{}
				}
				overlappingRoutes = append(overlappingRoutes, rt)
			}
		}
	}
	return overlappingRoutes, nil
}

func (router *ovgEdgeRouter) addRoute(route *Route) error {
	dups := make(map[*OVGNode]struct{}, len(route.OVGNodes))
	routeNodes := route.OVGNodes
	if route.GEdge.IsLoop() {
		// The source and target centers are the same node for a loop.
		routeNodes = routeNodes[1:]
	} else if len(routeNodes) >= 4 && router.graph.RootHierarchyKeyword {
		// A channel route inside its own container may bend at the
		// container's center or connect to a centered child. Ignore
		// just the synthetic center, keeping both ports and all bends.
		atCenter := func(n, other *layoutgraph.Node, p *OVGNode) bool {
			return n.IsContainer() && other.IsDescendantOf(n) && n.TopLeft != nil && *p.Point == *n.Center()
		}
		e := route.GEdge
		if atCenter(e.From, e.To, routeNodes[0]) {
			routeNodes = routeNodes[1:]
		} else if atCenter(e.To, e.From, routeNodes[len(routeNodes)-1]) {
			routeNodes = routeNodes[:len(routeNodes)-1]
		}
	}
	for i, n := range routeNodes {
		if err := router.work.step(); err != nil {
			return err
		}
		if _, ok := dups[n]; ok {
			return fmt.Errorf("found duplicate OVGNode (%+v) at index %d in route %s", n.Point, i, route.GEdge.DebugID())
		}
		dups[n] = struct{}{}
	}

	if label := route.GEdge.SourceArrowheadLabel; label != nil {
		if err := router.work.add(uint64(len(route.OVGNodes))); err != nil {
			return err
		}
		routePoints := route.createSegmentEndpoints()
		al := labeling.PositionArrowheadLabel(route.GEdge, false, routePoints)
		router.positionedLabels = append(router.positionedLabels, *al)
	}
	if label := route.GEdge.TargetArrowheadLabel; label != nil {
		if err := router.work.add(uint64(len(route.OVGNodes))); err != nil {
			return err
		}
		routePoints := route.createSegmentEndpoints()
		al := labeling.PositionArrowheadLabel(route.GEdge, true, routePoints)
		router.positionedLabels = append(router.positionedLabels, *al)
	}

	// A transparent stroke can still have visible endpoint labels. Keep
	// those and the exported route, but don't occupy ports or crossing tracks.
	router.routes = append(router.routes, route)
	if route.GEdge.IsInvisible {
		return router.work.check()
	}

	router.crossings.beginRoute()
	for i := 0; i < len(route.OVGNodes); i++ {
		if err := router.work.step(); err != nil {
			return err
		}
		start := route.OVGNodes[i]
		router.addRouteAtPoint(*start.Point, route)

		if i > 0 && i < len(route.OVGNodes)-2 {
			// only keep edges of the OVG path, ignore edges from port to center
			end := route.OVGNodes[i+1]
			segment := NewOVGEdge(start, end)
			before := len(router.edgeSet.edges)
			if err := router.edgeSet.addGuarded(segment, router.work); err != nil {
				return err
			}
			if before < len(router.edgeSet.edges) {
				if err := router.crossings.add(segment, router.work); err != nil {
					return err
				}
			}
		}
	}

	for i := 1; i < len(route.OVGNodes)-2; i++ {
		if err := router.work.step(); err != nil {
			return err
		}
		routeNode := route.OVGNodes[i]
		nextRouteNode := route.OVGNodes[i+1]
		axis, a, b := routeNode.Y, routeNode.X, nextRouteNode.X
		lines := router.crossings.horizontal
		if routeNode.X == nextRouteNode.X {
			axis, a, b = routeNode.X, routeNode.Y, nextRouteNode.Y
			lines = router.crossings.vertical
		}
		// Keep the same fractional-coordinate proximity test at the range boundaries.
		first := math.Nextafter(axis-pathNodeProximityFloor, math.Inf(-1))
		last := math.Nextafter(axis+pathNodeProximityFloor, math.Inf(1))
		err := lines.visit(first, last, min(a, b), max(a, b), router.work, func(coordinate float64, interval gridInterval) {
			if math.Abs(coordinate-axis) > pathNodeProximityFloor {
				return
			}
			router.markNearbyEdge(interval.edge)
			if coordinate == axis {
				router.addOverlappingRoute(interval.edge, route)
			}
		})
		if err != nil {
			return err
		}
	}
	return router.work.check()
}

// tablePorts finds the ports to connect the columns from source to target.
// By default, it returns ports on both sides of `source` and `target`, `facingPorts` forces it to return
// ports on facing sides, if they exists (for example, if source.Orientation(target) = geo.NONE, there are no facing ports)
func (router *ovgEdgeRouter) tablePorts(edge *layoutgraph.Edge, source, target *layoutgraph.Node, facingPorts bool) (sourcePorts, targetPorts map[*OVGNode]struct{}, err error) {
	getPorts := func(node *layoutgraph.Node, columnIndex int, orientations []geo.Orientation) (map[*OVGNode]struct{}, error) {
		ports := make(map[*OVGNode]struct{})
		for _, o := range orientations {
			// Port-index derivation scans the node's incident edges to account for
			// loop offsets before indexing the already-bounded port slice.
			if err := router.work.add(uint64(len(node.Edges)) + 1); err != nil {
				return nil, err
			}
			portIndex, isTableSide := nodeshape.TablePortIndex(node.Shape, o, columnIndex)
			if !isTableSide {
				portIndex = node.Shape.PortIndices(o)[columnIndex]
			}
			ports[router.ovg.Ports[node][portIndex]] = struct{}{}
		}
		return ports, nil
	}

	var sourceOrientations, targetOrientations []geo.Orientation
	if !facingPorts {
		sourceOrientations = []geo.Orientation{geo.Right, geo.Left}
		targetOrientations = []geo.Orientation{geo.Right, geo.Left}
	} else {
		switch source.Orientation(target) {
		case geo.Left, geo.TopLeft, geo.BottomLeft:
			sourceOrientations = []geo.Orientation{geo.Right}
			targetOrientations = []geo.Orientation{geo.Left}
		case geo.Right, geo.TopRight, geo.BottomRight:
			sourceOrientations = []geo.Orientation{geo.Left}
			targetOrientations = []geo.Orientation{geo.Right}
		}
	}

	if edge.FromTableColumnIndex != nil {
		sourcePorts, err = getPorts(source, *edge.FromTableColumnIndex, sourceOrientations)
		if err != nil {
			return nil, nil, err
		}
	}
	if edge.ToTableColumnIndex != nil {
		targetPorts, err = getPorts(target, *edge.ToTableColumnIndex, targetOrientations)
		if err != nil {
			return nil, nil, err
		}
	}
	return sourcePorts, targetPorts, nil
}

// blockPortsOutside blocks every port of node that allowed does not hold.
func (router *ovgEdgeRouter) blockPortsOutside(node *layoutgraph.Node, allowed map[*OVGNode]struct{}, blocked map[geo.Point]bool) error {
	for _, port := range router.ovg.Ports[node] {
		if err := router.work.step(); err != nil {
			return err
		}
		if _, exists := allowed[port]; !exists {
			blocked[*port.Point] = true
		}
	}
	return nil
}

// markAdjacentColumnNodes adds every peer of node (other than exclude)
// connected via an edge attached to node's exact columnIndex.
func (router *ovgEdgeRouter) markAdjacentColumnNodes(node *layoutgraph.Node, columnIndex int, exclude *layoutgraph.Node, into map[*layoutgraph.Node]bool) error {
	for _, e := range node.Edges {
		if err := router.work.step(); err != nil {
			return err
		}
		matches := (e.From == node && e.FromTableColumnIndex != nil && *e.FromTableColumnIndex == columnIndex) ||
			(e.To == node && e.ToTableColumnIndex != nil && *e.ToTableColumnIndex == columnIndex)
		if matches {
			if peer := node.Adjacent(e); peer != exclude {
				into[peer] = true
			}
		}
	}
	return nil
}

// Check only the projection of the face approached by the wire.
// A turn passing around the corner on the other axis remains usable.
func turnsIntoGridArrow(x, y, left, top, right, bottom, room float64, horizontal bool) bool {
	if horizontal {
		return y >= top && y <= bottom && x >= left-room && x <= right+room
	}
	return x >= left && x <= right && y >= top-room && y <= bottom+room
}
