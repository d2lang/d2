package routing

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/invariant"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/labeling"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/loops"
	"github.com/d2lang/d2/lib/geo"
)

type GenerateRouteResponse struct {
	Routes             []*Route
	Distance           float64
	BlindFallbackCount int
	Err                error
	Flavor             RouteGenerationFlavor
	work               *routeSearchWorkGuard
}

// isBetterRouteFlavorResponse ranks route flavor responses lexicographically:
// strictly fewer obstacle-blind fallbacks always win, breaking ties by lower
// penalized routing distance within geo.PRECISION.
func isBetterRouteFlavorResponse(candidate GenerateRouteResponse, bestBlindFallbacks int, leastDistance float64) bool {
	if candidate.BlindFallbackCount != bestBlindFallbacks {
		return candidate.BlindFallbackCount < bestBlindFallbacks
	}
	return geo.PrecisionCompare(candidate.Distance, leastDistance, geo.PRECISION) < 0
}

// routeWorkerPanic records a panic from a route-flavor worker for its
// coordinator. It intentionally does not carry a stack: invariant failures
// are reported as typed errors, while stack capture belongs at process or API
// boundaries that can keep it out of user-facing errors.
type routeWorkerPanic struct {
	flavor RouteGenerationFlavor
}

func (p *routeWorkerPanic) asError() error {
	return invariant.Errorf("edge routing flavor %s violated an invariant", p.flavor)
}

type routeFlavorWorker func(*ovgEdgeRouter, context.Context, bool) GenerateRouteResponse

type routeFlavorResult struct {
	index       int
	response    GenerateRouteResponse
	workerPanic *routeWorkerPanic
}

func runRouteFlavorWorker(
	ctx context.Context,
	index int,
	router *ovgEdgeRouter,
	straightLineFallback bool,
	worker routeFlavorWorker,
) (result routeFlavorResult) {
	var flavor RouteGenerationFlavor
	if router != nil {
		flavor = router.flavor
	}
	result.index = index
	result.response.Flavor = flavor
	defer func() {
		if recovered := recover(); recovered != nil {
			result = routeFlavorResult{
				index:       index,
				response:    GenerateRouteResponse{Flavor: flavor},
				workerPanic: &routeWorkerPanic{flavor: flavor},
			}
		}
	}()

	result.response = worker(router, ctx, straightLineFallback)
	// The coordinator owns flavor identity and ordering. Do not trust worker
	// output for either, even though the production worker currently sets both.
	result.response.Flavor = flavor
	// generateRoutes has now flushed its final work charge. An error
	// during that flush disqualifies an otherwise complete result.
	if router != nil && router.bound != nil {
		router.bound.completed(result.response)
	}
	return result
}

// An ordering is the only difference between flavors. When two sorts
// agree, keep the earlier flavor (the same tie-break used after routing).
// Tree fallback preparation may charge the first flavor extra, so only
// combine trials with the same remaining search budget.
func appendRouteFlavor(routers []*ovgEdgeRouter, router *ovgEdgeRouter) ([]*ovgEdgeRouter, error) {
	for _, prior := range routers {
		if prior.work.limit == router.work.limit && prior.work.used == router.work.used && slices.Equal(prior.edges, router.edges) {
			router.releaseSearchScratch()
			return routers, router.work.finish()
		}
	}
	return append(routers, router), nil
}

func generateRouteFlavorResponses(ctx context.Context, routers []*ovgEdgeRouter, straightLineFallback bool) ([]GenerateRouteResponse, error) {
	if len(routers) <= maxRouteSearchFlavors && len(routers) > 1 && shouldRunFlavorsInline(routers) {
		return generateRouteFlavorResponsesInline(ctx, routers, straightLineFallback, (*ovgEdgeRouter).generateRoutes)
	}
	return generateRouteFlavorResponsesWith(ctx, routers, straightLineFallback, (*ovgEdgeRouter).generateRoutes)
}

func shouldRunFlavorsInline(routers []*ovgEdgeRouter) bool {
	if len(routers) == 0 || routers[0] == nil || routers[0].ovg == nil {
		return false
	}
	edgeCount := len(routers[0].edges)
	nodeCount := len(routers[0].ovg.Nodes)
	return edgeCount <= 48 && nodeCount <= 2048 && edgeCount*nodeCount <= 32768
}

func generateRouteFlavorResponsesInline(
	ctx context.Context,
	routers []*ovgEdgeRouter,
	straightLineFallback bool,
	worker routeFlavorWorker,
) ([]GenerateRouteResponse, error) {
	responses := make([]GenerateRouteResponse, len(routers))
	for i, router := range routers {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("EdgeRouting: %w", err)
		}
		result := runRouteFlavorWorker(ctx, i, router, straightLineFallback, worker)
		if result.workerPanic != nil {
			return nil, result.workerPanic.asError()
		}
		responses[i] = result.response
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("EdgeRouting: %w", err)
	}
	return responses, nil
}

func generateRouteFlavorResponsesWith(
	ctx context.Context,
	routers []*ovgEdgeRouter,
	straightLineFallback bool,
	worker routeFlavorWorker,
) ([]GenerateRouteResponse, error) {
	n := len(routers)
	if n > maxRouteSearchFlavors {
		return nil, fmt.Errorf(
			"%w: edge routing declared %d flavors; limit %d",
			errRouteSearchWorkLimit,
			n,
			maxRouteSearchFlavors,
		)
	}
	if n == 1 {
		return generateRouteFlavorResponsesInline(ctx, routers, straightLineFallback, worker)
	}
	workerCtx, cancelWorkers := context.WithCancel(ctx)
	defer cancelWorkers()

	var results [maxRouteSearchFlavors]routeFlavorResult
	runRouteFlavors(n, func(i int) {
		res := runRouteFlavorWorker(workerCtx, i, routers[i], straightLineFallback, worker)
		results[i] = res
		if res.workerPanic != nil {
			// A panic invalidates the whole routing attempt. Cancel sibling work
			// immediately; runRouteFlavors still joins every worker before returning.
			cancelWorkers()
		}
	})
	return finalizeRouteFlavorResults(ctx, results[:n])
}

func finalizeRouteFlavorResults(ctx context.Context, results []routeFlavorResult) ([]GenerateRouteResponse, error) {
	for i := range results {
		if results[i].workerPanic != nil {
			return nil, results[i].workerPanic.asError()
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("EdgeRouting: %w", err)
	}
	responses := make([]GenerateRouteResponse, len(results))
	for i := range results {
		responses[i] = results[i].response
	}
	return responses, nil
}

func successfulRouteFlavorResponses(responses []GenerateRouteResponse) (map[RouteGenerationFlavor]GenerateRouteResponse, error) {
	successful := make(map[RouteGenerationFlavor]GenerateRouteResponse, len(responses))
	var firstError error
	for _, response := range responses {
		if response.Err != nil {
			// An ordinary flavor can fail while another valid flavor succeeds. The
			// whole-stage aggregate is different: once exhausted, accepting a flavor
			// that happened to finish first would make the resource bound depend on
			// goroutine scheduling and let total routing work exceed its contract.
			if errors.Is(response.Err, errRouteStageWorkLimit) {
				return nil, response.Err
			}
			if firstError == nil {
				firstError = response.Err
			}
			continue
		}
		successful[response.Flavor] = response
	}

	if len(successful) > 0 {
		return successful, nil
	}
	if firstError != nil {
		return nil, firstError
	}
	return nil, invariant.New("edge routing produced no flavor responses")
}

type selectedRouteUpdate struct {
	edge   *layoutgraph.Edge
	points []*geo.Point
}

// finalizeSelectedRoutes accounts route grouping, sorting, reversal, and point
// materialization against the winning flavor's remaining budget. All fallible
// work completes before graph edges are changed, preserving route atomicity.
func finalizeSelectedRoutes(
	ctx context.Context,
	g *layoutgraph.Graph,
	routes []*Route,
	selectedEdges map[*layoutgraph.Edge]struct{},
	work *routeSearchWorkGuard,
	reorderParallelEdges bool,
) (err error) {
	updates, err := prepareSelectedRoutes(ctx, g, routes, selectedEdges, work, reorderParallelEdges)
	if err != nil {
		return err
	}
	applyRouteUpdates(updates)
	return nil
}

func applyRouteUpdates(updates []selectedRouteUpdate) {
	for _, update := range updates {
		update.edge.Points = update.points
	}
}

func prepareSelectedRoutes(
	ctx context.Context,
	g *layoutgraph.Graph,
	routes []*Route,
	selectedEdges map[*layoutgraph.Edge]struct{},
	work *routeSearchWorkGuard,
	reorderParallelEdges bool,
) (updates []selectedRouteUpdate, err error) {
	if work == nil {
		return nil, invariant.New("selected edge-routing flavor has no work guard")
	}
	if g == nil {
		return nil, invariant.New("selected edge-routing flavor has no graph")
	}
	if err := work.bind(ctx); err != nil {
		return nil, err
	}
	finished := false
	defer func() {
		if !finished {
			if chargeErr := work.finish(); chargeErr != nil {
				err = chargeErr
			}
		}
	}()
	if selectedEdges != nil {
		selectedRoutes := make([]*Route, 0, len(selectedEdges))
		found := make(map[*layoutgraph.Edge]struct{}, len(selectedEdges))
		for _, route := range routes {
			if err := work.step(); err != nil {
				return nil, err
			}
			if route == nil {
				return nil, invariant.New("selected edge-routing flavor produced a nil route")
			}
			if _, selected := selectedEdges[route.GEdge]; !selected {
				continue
			}
			if _, duplicate := found[route.GEdge]; duplicate {
				return nil, invariant.New("selected edge-routing flavor produced duplicate routes for an edge")
			}
			found[route.GEdge] = struct{}{}
			selectedRoutes = append(selectedRoutes, route)
		}
		if len(found) != len(selectedEdges) {
			return nil, invariant.New("selected edge-routing flavor omitted a requested edge")
		}
		routes = selectedRoutes
	}

	for _, route := range routes {
		if err := work.step(); err != nil {
			return nil, err
		}
		if route == nil || route.GEdge == nil || route.GEdge.From == nil || route.GEdge.To == nil || len(route.OVGNodes) < 2 {
			return nil, invariant.New("selected edge-routing flavor produced an invalid route")
		}
		for _, node := range route.OVGNodes {
			if err := work.step(); err != nil {
				return nil, err
			}
			if node == nil || node.Point == nil {
				return nil, invariant.New("selected edge-routing flavor produced an invalid route node")
			}
		}
	}

	if reorderParallelEdges {
		if err := reorderSelectedRoutes(g, routes, work); err != nil {
			return nil, err
		}
	}

	if err := work.add(uint64(len(routes))); err != nil {
		return nil, err
	}
	updates = make([]selectedRouteUpdate, 0, len(routes))
	for _, route := range routes {
		if err := work.step(); err != nil {
			return nil, err
		}
		if err := work.add(uint64(len(route.OVGNodes))); err != nil {
			return nil, err
		}
		updates = append(updates, selectedRouteUpdate{
			edge:   route.GEdge,
			points: route.createSegmentEndpoints(),
		})
	}
	if err := work.finish(); err != nil {
		return nil, err
	}

	finished = true
	return updates, nil
}

func reorderSelectedRoutes(g *layoutgraph.Graph, routes []*Route, work *routeSearchWorkGuard) error {
	if err := work.add(uint64(len(routes))); err != nil {
		return err
	}
	buckets := make([][]*Route, 0)
	grouped := make(map[*Route]struct{}, len(routes))
	for index, route := range routes {
		if err := work.step(); err != nil {
			return err
		}
		if _, ok := grouped[route]; ok {
			continue
		}
		bucket := []*Route{route}
		grouped[route] = struct{}{}
		for _, other := range routes[index+1:] {
			if err := work.step(); err != nil {
				return err
			}
			if _, ok := grouped[other]; ok {
				continue
			}
			canSwap, err := route.canSwapEdgesGuarded(other, routes, work)
			if err != nil {
				return err
			}
			if canSwap {
				bucket = append(bucket, other)
				grouped[other] = struct{}{}
			}
		}
		if len(bucket) > 1 {
			buckets = append(buckets, bucket)
		}
	}

	if err := work.add(uint64(len(g.Edges))); err != nil {
		return err
	}
	edgeIndices := make(map[*layoutgraph.Edge]int, len(g.Edges))
	for index, edge := range g.Edges {
		if err := work.step(); err != nil {
			return err
		}
		edgeIndices[edge] = index
	}

	for _, bucket := range buckets {
		if err := work.step(); err != nil {
			return err
		}
		if err := work.reserveSort(len(bucket)); err != nil {
			return err
		}
		// Sort bucket from left-right or top-bottom anchored to one canonical
		// endpoint so the comparator is strictly antisymmetric across opposite edges.
		anchor := bucket[0].GEdge.From
		vertical := anchor.Orientation(bucket[0].GEdge.To).IsVertical()
		portAtAnchor := func(r *Route) geo.Point {
			if r.GEdge.From == anchor {
				return r.FromPort
			}
			return r.ToPort
		}
		sort.Slice(bucket, func(i, j int) bool {
			p1, p2 := portAtAnchor(bucket[i]), portAtAnchor(bucket[j])
			if vertical {
				return p1.X < p2.X
			}
			return p1.Y < p2.Y
		})

		if err := work.add(uint64(len(bucket))); err != nil {
			return err
		}
		edges := make([]*layoutgraph.Edge, len(bucket))
		for index, route := range bucket {
			if err := work.step(); err != nil {
				return err
			}
			edges[index] = route.GEdge
		}
		if err := work.reserveSort(len(edges)); err != nil {
			return err
		}
		sort.Slice(edges, func(i, j int) bool {
			left, leftFound := edgeIndices[edges[i]]
			if !leftFound {
				left = -1
			}
			right, rightFound := edgeIndices[edges[j]]
			if !rightFound {
				right = -1
			}
			return left < right
		})

		for index, route := range bucket {
			if err := work.step(); err != nil {
				return err
			}
			if route.GEdge.From != edges[index].From {
				if err := work.add(uint64(len(route.OVGNodes))); err != nil {
					return err
				}
				route.FromPort, route.ToPort = route.ToPort, route.FromPort
				slices.Reverse(route.OVGNodes)
			}
			route.GEdge = edges[index]
		}
	}
	return work.check()
}

type multiFlavorHierarchyKey struct{}

// WithMultiFlavorHierarchy opts a directed hierarchy routing call into trying
// shortest-first and longest-first edge orderings alongside TopDownLeftRight so
// long skip edges can route cleanly around occupied interior corridors.
func WithMultiFlavorHierarchy(ctx context.Context) context.Context {
	return context.WithValue(ctx, multiFlavorHierarchyKey{}, true)
}

func useMultiFlavorHierarchy(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(multiFlavorHierarchyKey{}).(bool)
	return v
}

type directedFlowOrderKey struct{}

// WithDirectedFlowOrder opts a directed hierarchy routing call into ordering
// TopDownLeftRight along the active directed flow axis regardless of whether
// dynamic face ports or multi-flavor routing are enabled.
func WithDirectedFlowOrder(ctx context.Context) context.Context {
	return context.WithValue(ctx, directedFlowOrderKey{}, true)
}

func useDirectedFlowOrder(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(directedFlowOrderKey{}).(bool)
	return v
}

type directedFacePortsKey struct{}

// WithDirectedFacePorts opts a directed hierarchy routing call into adding
// evenly spaced ports on stretched forward faces and preferring forward-face
// ports when a face has enough distinct slots for all its forward edges.
func WithDirectedFacePorts(ctx context.Context) context.Context {
	return context.WithValue(ctx, directedFacePortsKey{}, true)
}

func useDirectedFacePorts(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(directedFacePortsKey{}).(bool)
	return v
}

type keywordFacePortsKey struct{}

// WithKeywordFacePorts opts a routing call into placing evenly-spaced flow-face
// ports on wide multi-edge rectangular leaves inside shape: hierarchy scopes.
func WithKeywordFacePorts(ctx context.Context) context.Context {
	return context.WithValue(ctx, keywordFacePortsKey{}, true)
}

func useKeywordFacePorts(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(keywordFacePortsKey{}).(bool)
	return v
}

type elasticMultiPortsKey struct{}

// WithElasticMultiPorts opts a routing call into supplementing the default
// 3-port snap grid on wide/tall flat-faced leaves carrying >= 3 incident edges.
func WithElasticMultiPorts(ctx context.Context) context.Context {
	return context.WithValue(ctx, elasticMultiPortsKey{}, true)
}

func useElasticMultiPorts(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(elasticMultiPortsKey{}).(bool)
	return v
}

type directedCrossingFloorKey struct{}

// WithDirectedCrossingTurnFloor enforces a minimum crossing-to-turn cost
// multiplier on every routed subgraph (including split components) so long
// skip edges prefer clean orthogonal detours over interior crossings.
func WithDirectedCrossingTurnFloor(ctx context.Context, multiplier float64) context.Context {
	return context.WithValue(ctx, directedCrossingFloorKey{}, multiplier)
}

func directedCrossingTurnFloor(ctx context.Context) float64 {
	if ctx == nil {
		return 0
	}
	v, _ := ctx.Value(directedCrossingFloorKey{}).(float64)
	return v
}

type avoidNodeLabelsKey struct{}

// WithAvoidNodeLabels opts a routing call into bypassing slingshot and heavily
// penalizing segments that cross node or container title boxes.
func WithAvoidNodeLabels(ctx context.Context) context.Context {
	return context.WithValue(ctx, avoidNodeLabelsKey{}, true)
}

func avoidNodeLabels(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(avoidNodeLabelsKey{}).(bool)
	return v
}

// prepareDirectedRoutingPolicy caches routing costs, applies any directed
// crossing-to-turn floor for the duration of this routing pass (returning a
// restore hook so downstream stages see consistent costs regardless of
// component splitting), and selects the edge-routing flavors.
func prepareDirectedRoutingPolicy(ctx context.Context, g *layoutgraph.Graph) ([]RouteGenerationFlavor, func()) {
	cc := g.CrossingCost()
	tc := g.TurnCost()
	nc := g.NonCenterPortCost()
	restore := func() {}
	if mult := directedCrossingTurnFloor(ctx); mult > 0 {
		if minCC := mult * tc; cc < minCC {
			orig := layoutgraph.RoutingCostState{
				Crossing:      cc,
				Turn:          tc,
				NonCenterPort: nc,
			}
			g.RestoreRoutingCosts(layoutgraph.RoutingCostState{
				Crossing:      minCC,
				Turn:          tc,
				NonCenterPort: nc,
			})
			restore = func() { g.RestoreRoutingCosts(orig) }
		}
	}
	flavors := []RouteGenerationFlavor{ShortestToLongest, LongestToShortest, Default}
	if len(g.Nodes) > 0 && g.Nodes[0].Hierarchy != nil {
		if useMultiFlavorHierarchy(ctx) {
			flavors = []RouteGenerationFlavor{TopDownLeftRight, ShortestToLongest, LongestToShortest}
		} else {
			flavors = []RouteGenerationFlavor{TopDownLeftRight}
		}
	}
	return flavors, restore
}

func routeEdgesWithResourceGuards(
	ctx context.Context,
	g *layoutgraph.Graph,
	nearbyNodes []*layoutgraph.Node,
	ovgGuard *ovgBuildGuard,
	searchWorkLimit uint64,
) (*OVG, error) {
	ovg, err := buildOVGFromGraphWithGuard(g, nearbyNodes, ovgGuard)
	if err != nil {
		return ovg, err
	}

	// Route all tree edges first, then route the remaining edges
	existingRoutes := make([]*Route, 0)
	isTreeEdge := g.TreeEdgeMap()
	g.AddIsolatedTreeEdges(isTreeEdge)

	var parentByAnnotation map[*layoutgraph.Edge]*layoutgraph.Node
	var annotationCount map[*layoutgraph.Node]int
	var treeFaceByEdge map[*layoutgraph.Edge]treeParentFaceKey
	treePlan := buildTreeFacePlan(g, ovg.Ports)
	existingPortEdges := make(map[*OVGNode][]*layoutgraph.Edge)
	isRouted := map[*layoutgraph.Edge]struct{}{}
	loopObstacles := g.Nodes
	if len(nearbyNodes) > 0 {
		loopObstacles = make([]*layoutgraph.Node, 0, len(g.Nodes)+len(nearbyNodes))
		loopObstacles = append(loopObstacles, g.Nodes...)
		loopObstacles = append(loopObstacles, nearbyNodes...)
	}
	for _, node := range g.Nodes {
		// we route each tree edge by iterating over the tree nodes, and routing with its sentinel edge
		// this way we know the edge parent/child relation (tree.Node is the child), and that the node is in nodeToTree (not a rootSentinel)
		if tree, has := g.NodeToTree[node]; has {
			// we don't route the edge from tree root to rootSentinel here since the root may move relative to the rootSentinel
			if _, is := isTreeEdge[tree.SentinelEdge]; !is {
				continue
			}

			route, err := routeSentinelEdge(tree, ovg.Ports, ovg.Centers, existingPortEdges, treePlan)
			if err != nil {
				continue
			}

			e, parent := tree.SentinelEdge, tree.SentinelNode()
			if (e.From == parent && e.SourceArrowheadLabel != nil) || (e.To == parent && e.TargetArrowheadLabel != nil) {
				if parentByAnnotation == nil {
					parentByAnnotation = make(map[*layoutgraph.Edge]*layoutgraph.Node)
					annotationCount = make(map[*layoutgraph.Node]int)
				}
				parentByAnnotation[e] = parent
				annotationCount[parent]++
			}
			if len(treePlan.overflowFaces) > 0 {
				if treeFaceByEdge == nil {
					treeFaceByEdge = make(map[*layoutgraph.Edge]treeParentFaceKey)
				}
				treeFaceByEdge[e] = treeParentFaceKey{parent: parent, orientation: tree.Orientation}
			}

			existingRoutes = append(existingRoutes, route)
			fromPort := route.OVGNodes[1]
			toPort := route.OVGNodes[len(route.OVGNodes)-2]
			existingPortEdges[fromPort] = append(existingPortEdges[fromPort], e)
			existingPortEdges[toPort] = append(existingPortEdges[toPort], e)
			isRouted[tree.SentinelEdge] = struct{}{}
		} else {
			for _, routedEdge := range loops.RouteAvoidingObstacles(node, loopObstacles, nil) {
				existingRoutes = append(existingRoutes, makeLoopRoute(routedEdge, routedEdge.Points, ovg))
				isRouted[routedEdge] = struct{}{}
			}
		}
	}
	// Keep a complete tree drawing as a fallback. A shared trunk cannot
	// show multiple annotations anchored at the same port, nor fit more
	// style-distinct sibling branches than ports on the parent's facing side.
	// Let the OVG router score alternate ports for those overflow branches.
	var treeFallback []*Route
	competingAnnotations := false
	for parent, count := range annotationCount {
		if err := ovgGuard.step(); err != nil {
			return ovg, err
		}
		// Giving each caption its own port is impossible at this junction.
		if count > len(ovg.Ports[parent]) {
			delete(annotationCount, parent)
		} else if count > 1 {
			competingAnnotations = true
		}
	}
	unrouteAnnotations := competingAnnotations && len(existingRoutes) == len(g.Edges)
	unrouteOverflowStyles := len(treePlan.overflowFaces) > 0
	if unrouteAnnotations || unrouteOverflowStyles {
		if len(existingRoutes) == len(g.Edges) {
			treeFallback = existingRoutes
		}
		kept := make([]*Route, 0, len(existingRoutes))
		for _, route := range existingRoutes {
			if err := ovgGuard.step(); err != nil {
				return ovg, err
			}
			drop := (unrouteAnnotations && annotationCount[parentByAnnotation[route.GEdge]] > 1) ||
				(unrouteOverflowStyles && treePlan.overflowFaces[treeFaceByEdge[route.GEdge]])
			if drop {
				delete(isRouted, route.GEdge)
			} else {
				kept = append(kept, route)
			}
		}
		existingRoutes = kept
	}

	unroutedEdges := make([]*layoutgraph.Edge, 0, len(g.Edges))
	for _, e := range g.Edges {
		if _, is := isRouted[e]; !is {
			unroutedEdges = append(unroutedEdges, e)
		}
	}

	flavors, restoreCosts := prepareDirectedRoutingPolicy(ctx, g)
	defer restoreCosts()
	if len(unroutedEdges) < 2 && treeFallback == nil {
		flavors = flavors[:1]
	}
	routers := make([]*ovgEdgeRouter, 0, len(flavors))
	var shared ovgRouterShared
	var fallback []selectedRouteUpdate
	for i, flavor := range flavors {
		work, err := newRouteSearchWorkGuard(ctx, flavor, searchWorkLimit)
		if err != nil {
			return ovg, err
		}
		if i == 0 && treeFallback != nil {
			// Sentinel edges have one route per parent-child pair, and loops
			// never exchange routes. Their original endpoints can be prepared
			// without reordering or mutating any route used by the workers.
			fallback, err = prepareSelectedRoutes(ctx, g, treeFallback, nil, work, false)
			if err != nil {
				return ovg, err
			}
		}
		router, err := newSharingOVGEdgeRouter(work, ovg, g, existingRoutes, unroutedEdges, &shared)
		if err != nil {
			if fallback != nil && errors.Is(err, errRouteSearchWorkLimit) {
				continue
			}
			return ovg, err
		}
		routers, err = appendRouteFlavor(routers, router)
		if err != nil {
			return ovg, err
		}
	}
	// Tree captions can disqualify a fully routed alternative later.
	if fallback == nil {
		shareFlavorBound(routers, ovgGuard)
	}
	responses, err := generateRouteFlavorResponses(ctx, routers, true)
	if err != nil {
		return ovg, err
	}
	// Every worker has returned normally; the routers do not search again.
	releaseRouterScratch(routers)
	ovg.releaseSearchGraph()
	shared.releaseLines()

	var bestRoutes []*Route
	var bestWork *routeSearchWorkGuard
	bestBlindFallbacks := math.MaxInt
	leastDistance := math.Inf(1)

	if fallback != nil {
		// Only the individual search limit can abandon an optional trial.
		// Keep aggregate, cancellation, and other failures for the normal
		// response selection below.
		responses = slices.DeleteFunc(responses, func(response GenerateRouteResponse) bool {
			return errors.Is(response.Err, errRouteSearchWorkLimit)
		})
	}
	var flavorToResponse map[RouteGenerationFlavor]GenerateRouteResponse
	if len(responses) > 0 || fallback == nil {
		flavorToResponse, err = successfulRouteFlavorResponses(responses)
		if err != nil {
			return ovg, err
		}
	}

	// Compare responses in fixed order. Prefer flavors with fewer obstacle-blind
	// straight-line fallbacks before comparing penalized distance. If changed
	// ports would hide text behind a node, leave those routes out of the comparison.
	for _, flavor := range flavors {
		response, has := flavorToResponse[flavor]
		if !has || !isBetterRouteFlavorResponse(response, bestBlindFallbacks, leastDistance) {
			continue
		}
		if fallback != nil {
			clear, err := treeCaptionsClearNodes(ctx, response.Routes, parentByAnnotation, annotationCount, g.Nodes, nearbyNodes, response.work)
			if chargeErr := response.work.finish(); chargeErr != nil {
				return ovg, chargeErr
			}
			if err != nil && !errors.Is(err, errRouteSearchWorkLimit) {
				return ovg, err
			}
			if !clear {
				continue
			}
		}
		bestBlindFallbacks = response.BlindFallbackCount
		leastDistance, bestRoutes, bestWork = response.Distance, response.Routes, response.work
	}

	if bestWork != nil && fallback != nil && len(parentByAnnotation) == 2 {
		hide, err := obscuresOpposingTreeCaptions(ctx, treeFallback, bestRoutes, parentByAnnotation, annotationCount, g.Nodes, nearbyNodes, bestWork)
		if chargeErr := bestWork.finish(); chargeErr != nil {
			return ovg, chargeErr
		}
		if err != nil && !errors.Is(err, errRouteSearchWorkLimit) {
			return ovg, err
		}
		if hide || err != nil {
			bestWork = nil
		}
	}
	if bestWork != nil || fallback == nil {
		err := finalizeSelectedRoutes(ctx, g, bestRoutes, nil, bestWork, true)
		if err == nil || fallback == nil || !errors.Is(err, errRouteSearchWorkLimit) {
			return ovg, err
		}
	}
	if err := ctx.Err(); err != nil {
		return ovg, err
	}
	applyRouteUpdates(fallback)

	return ovg, nil
}

// A shared port can display two captions on opposite sides of its trunk when
// one edge was authored in reverse. Keep that port if separating the branches
// would make the two captions overlap, and the shared routes clear all bodies.
func obscuresOpposingTreeCaptions(ctx context.Context, ready, selected []*Route, parents map[*layoutgraph.Edge]*layoutgraph.Node, counts map[*layoutgraph.Node]int, nodes, nearby []*layoutgraph.Node, work *routeSearchWorkGuard) (bool, error) {
	reversed := 0
	minEdges := math.MaxInt
	for e, parent := range parents {
		if len(parent.Edges) < 2 || e.Label != nil || (e.From == parent && e.TargetArrowheadLabel != nil) || (e.To == parent && e.SourceArrowheadLabel != nil) {
			return false, nil
		}
		minEdges = min(minEdges, len(parent.Edges))
		if e.ReversedForLayout {
			reversed++
		}
	}
	if reversed != 1 {
		return false, nil
	}
	for pass, routes := range [][]*Route{selected, ready} {
		var first *labeling.PositionedArrowheadLabel
		var firstPort *geo.Point
		for _, r := range routes {
			if err := work.step(); err != nil {
				return false, err
			}
			e := r.GEdge
			parent := parents[e]
			if parent == nil {
				continue
			}
			if err := work.add(uint64(len(r.OVGNodes))); err != nil {
				return false, err
			}
			points := r.createSegmentEndpoints()
			// Straightening and segment balancing can still move doglegs and
			// centered ports on larger fans. Only compare off-center one-bend
			// exits when additional unannotated branches share the parent.
			if pass == 0 && minEdges >= 3 && len(points) != 3 {
				return false, nil
			}
			target := e.To == parent
			caption := labeling.PositionArrowheadLabel(e, target, points)
			if caption == nil || caption.Width <= 0 || caption.Height <= 0 {
				return false, nil
			}
			port := points[0]
			if target {
				port = points[len(points)-1]
			}
			if first == nil {
				first, firstPort = caption, port
				continue
			}
			overlap := first.Box.Overlaps(caption.Box)
			if pass == 0 {
				sameFace := port.X == firstPort.X && (port.X == parent.TopLeft.X || port.X == parent.TopLeft.X+parent.Width) ||
					port.Y == firstPort.Y && (port.Y == parent.TopLeft.Y || port.Y == parent.TopLeft.Y+parent.Height)
				if minEdges >= 3 {
					center := parent.Center()
					straddle := func(a, b, mid float64) bool { return min(a, b) < mid-1 && max(a, b) > mid+1 }
					sameFace = port.X == firstPort.X && straddle(port.Y, firstPort.Y, center.Y) ||
						port.Y == firstPort.Y && straddle(port.X, firstPort.X, center.X)
				}
				if !sameFace || !overlap {
					return false, nil
				}
				break
			}
			if overlap || !port.Equals(firstPort) {
				return false, nil
			}
			return treeCaptionsClearNodes(ctx, ready, parents, counts, nodes, nearby, work)
		}
	}
	return false, nil
}

// A long caption can follow the path past its first bend and land on a
// different body. Measure the complete path before accepting new ports.
func treeCaptionsClearNodes(ctx context.Context, routes []*Route, parentByEdge map[*layoutgraph.Edge]*layoutgraph.Node, counts map[*layoutgraph.Node]int, nodes, nearby []*layoutgraph.Node, work *routeSearchWorkGuard) (bool, error) {
	if err := work.bind(ctx); err != nil {
		return false, err
	}
	for _, route := range routes {
		if err := work.step(); err != nil {
			return false, err
		}
		e := route.GEdge
		if counts[parentByEdge[e]] <= 1 {
			continue
		}
		if err := work.add(uint64(len(route.OVGNodes))); err != nil {
			return false, err
		}
		points := route.createSegmentEndpoints()
		src := labeling.PositionArrowheadLabel(e, false, points)
		dst := labeling.PositionArrowheadLabel(e, true, points)
		for _, group := range [][]*layoutgraph.Node{nodes, nearby} {
			for _, n := range group {
				if err := work.step(); err != nil {
					return false, err
				}
				if !n.IsContainer() && ((src != nil && src.Box.Overlaps(n.Box)) || (dst != nil && dst.Box.Overlaps(n.Box))) {
					return false, nil
				}
			}
		}
	}
	return true, nil
}

func routeAdditionalEdgesWithLimits(ctx context.Context, g *layoutgraph.Graph, edges []*layoutgraph.Edge, limits ovgBuildLimits) (*OVG, error) {
	return routeAdditionalEdgesWithResourceLimits(ctx, g, edges, limits, maxRouteSearchWorkUnits)
}

func routeAdditionalEdgesWithResourceLimits(
	ctx context.Context,
	g *layoutgraph.Graph,
	edges []*layoutgraph.Edge,
	limits ovgBuildLimits,
	searchWorkLimit uint64,
) (*OVG, error) {
	newEdges := make(map[*layoutgraph.Edge]struct{})
	gridLinks := false
	for _, e := range edges {
		newEdges[e] = struct{}{}
		gridLinks = gridLinks || e != nil && e.From != nil && e.To != nil && e.From.GridCell && e.To.GridCell
	}

	ovg, err := buildOVGFromGraphWithLimits(ctx, g, nil, limits)
	if err != nil {
		return ovg, err
	}
	guard := ovg.buildGuard

	// Seed loops with distinct attachments. A search from a node back to
	// itself can return a single point.
	searchEdges := edges
	existingRoutes := make([]*Route, 0)
	if slices.ContainsFunc(edges, (*layoutgraph.Edge).IsLoop) {
		searchEdges = make([]*layoutgraph.Edge, 0, len(edges))
		planned := make(map[*layoutgraph.Node]bool)
		for _, e := range edges {
			if err := guard.step(); err != nil {
				return ovg, err
			}
			if !e.IsLoop() {
				searchEdges = append(searchEdges, e)
				continue
			}
			if !planned[e.From] {
				// The plan sorts the incident edges and the occupied bands once
				// per node and inspects each retained loop's existing path.
				for range 2 {
					if err := guard.reserveSortWork(len(e.From.Edges)); err != nil {
						return ovg, err
					}
				}
				for _, incident := range e.From.Edges {
					units := 1
					if _, moving := newEdges[incident]; !moving && incident.IsLoop() {
						units += len(incident.Points)
					}
					if err := guard.reserveWork(uint64(units)); err != nil {
						return ovg, err
					}
				}
				loops.RouteSelected(e.From, newEdges)
				planned[e.From] = true
			}
			points := e.Points
			if len(points) < 2 {
				return ovg, fmt.Errorf("loop %d missing from its endpoint's incident edges", e.IDValue())
			}
			existingRoutes = append(existingRoutes, makeLoopRoute(e, points, ovg))
		}
	}
	for _, e := range g.Edges {
		if err := guard.step(); err != nil {
			return ovg, err
		}
		if _, in := newEdges[e]; in {
			continue
		}

		var ovgNodes []*OVGNode
		var lastPoint *geo.Point

		addPoint := func(p *geo.Point) error {
			if err := guard.step(); err != nil {
				return err
			}
			// Skip if this point is the same as the last one
			if lastPoint != nil && *lastPoint == *p {
				return nil
			}
			lastPoint = p

			var ovgNode *OVGNode
			var has bool
			if ovgNode, has = ovg.OccupiedPoints[*p]; has {
				ovgNodes = append(ovgNodes, ovgNode)
			} else {
				ovgNode = NewOVGNode(p)
				// The base OVG was indexed before authoritative routes were added.
				ovgNode.Index = len(ovg.Nodes)
				ovgNodes = append(ovgNodes, ovgNode)
				if err := guard.addNodeUnchecked(ovg, ovgNode); err != nil {
					return err
				}
			}

			// Only connect if we have at least 2 different points
			if len(ovgNodes) > 1 {
				if _, err := guard.connect(ovg, ovgNodes[len(ovgNodes)-2], ovgNodes[len(ovgNodes)-1]); err != nil {
					return err
				}
			}
			return nil
		}

		if err := addPoint(e.From.Center()); err != nil {
			return ovg, err
		}
		for _, p := range e.Points {
			if err := addPoint(p); err != nil {
				return ovg, err
			}
		}
		if err := addPoint(e.To.Center()); err != nil {
			return ovg, err
		}

		// Only create route if we have at least 2 different points
		if len(ovgNodes) > 1 {
			// An inset outline (e.g. the tail of a short callout) can
			// put a channel port at the node center. addPoint coalesces
			// those coordinates. Restore the synthetic endpoint outside
			// the visibility graph so the route keeps both real ports.
			if g.RootHierarchyKeyword && !e.IsLoop() {
				if p := ovgNodes[0].Point; *p == *e.Points[0] {
					ovgNodes = slices.Insert(ovgNodes, 0, NewOVGNode(p))
				}
				if p := ovgNodes[len(ovgNodes)-1].Point; *p == *e.Points[len(e.Points)-1] {
					ovgNodes = append(ovgNodes, NewOVGNode(p))
				}
			}
			route := &Route{
				GEdge:    e,
				OVGNodes: ovgNodes,
				FromPort: *e.Points[0],
				ToPort:   *e.Points[len(e.Points)-1],
			}
			existingRoutes = append(existingRoutes, route)
		}
	}
	if err := guard.flushStage(); err != nil {
		return ovg, err
	}

	flavors, restoreCosts := prepareDirectedRoutingPolicy(ctx, g)
	defer restoreCosts()
	if len(searchEdges) < 2 {
		flavors = flavors[:1]
	}
	routers := make([]*ovgEdgeRouter, 0, len(flavors))
	var shared ovgRouterShared
	for _, flavor := range flavors {
		work, err := newRouteSearchWorkGuard(ctx, flavor, searchWorkLimit)
		if err != nil {
			return ovg, err
		}
		router, err := newSharingOVGEdgeRouter(work, ovg, g, existingRoutes, searchEdges, &shared)
		if err != nil {
			return ovg, err
		}
		router.considerNodeLabels = true
		routers, err = appendRouteFlavor(routers, router)
		if err != nil {
			return ovg, err
		}
	}
	responses, err := generateRouteFlavorResponses(ctx, routers, true)
	if err != nil {
		return ovg, err
	}
	// Every worker has returned normally; the routers do not search again.
	releaseRouterScratch(routers)
	ovg.releaseSearchGraph()
	shared.releaseLines()

	var bestRoutes []*Route
	var bestWork *routeSearchWorkGuard
	bestBlindFallbacks := math.MaxInt
	leastDistance := math.Inf(1)

	flavorToResponse, err := successfulRouteFlavorResponses(responses)
	if err != nil {
		return ovg, err
	}

	// compare responses in fixed order, preferring fewer obstacle-blind fallbacks
	for _, flavor := range flavors {
		if response, has := flavorToResponse[flavor]; has {
			if isBetterRouteFlavorResponse(response, bestBlindFallbacks, leastDistance) {
				bestBlindFallbacks = response.BlindFallbackCount
				leastDistance = response.Distance
				bestRoutes = response.Routes
				bestWork = response.work
			}
		}
	}

	// Repair only the chosen routes. Comparing a repaired partial layout
	// to an ordinary one skews the crossing costs of the remaining edges.
	// A link between descendants of a nested grid can have ordinary
	// containers at both ends, even when neither endpoint is a grid cell.
	if gridLinks || slices.ContainsFunc(g.Nodes, func(n *layoutgraph.Node) bool { return n.GridFrame }) {
		for _, router := range routers {
			if router.work == bestWork {
				if err := router.repairGridRoutes(ctx, bestRoutes, newEdges); err != nil {
					if chargeErr := bestWork.finish(); chargeErr != nil {
						return ovg, chargeErr
					}
					return ovg, err
				}
				break
			}
		}
	}

	if err := finalizeSelectedRoutes(ctx, g, bestRoutes, newEdges, bestWork, false); err != nil {
		return ovg, err
	}

	return ovg, nil
}

// For Trees, ideal route between parent & child is S shaped bend or straight line
// .  e.g    ┌───┐        ┌───┐
// .         │   │        │   │
// .         └─▲─┘        └─▲─┘
// .       ┌───┴───┐        │
// .     ┌─┴─┐   ┌─┴─┐    ┌─┴─┐
// .     │   │   │   │    │   │
// .     └─▲─┘   └───┘    └─▲─┘
// .   ┌───┴───┐            │
// . ┌─┴─┐   ┌─┴─┐        ┌─┴─┐
// . │   │   │   │        │   │
// . └───┘   └───┘        └───┘
func routeSentinelEdge(tree *layoutgraph.Tree,
	portNodes map[*layoutgraph.Node][]*OVGNode,
	centers map[*layoutgraph.Node]*OVGNode,
	portEdges map[*OVGNode][]*layoutgraph.Edge,
	plan *treeFacePlan,
) (*Route, error) {
	// Note: we are the child node since we are considering the sentinel edge
	edge := tree.SentinelEdge
	treePath := treeEdgePath(tree, portNodes, portEdges, plan)

	nodesFromSourcePortToTargetPort, err := routeInSShape(treePath)
	if err != nil {
		return nil, err
	}

	// validate route
	for _, n := range nodesFromSourcePortToTargetPort {
		if n.isPort() {
			validOwner := false
			n.forEachPortOwner(func(owner *layoutgraph.Node, _ ovgPortMetadata) bool {
				if edge.From.IsDescendantOf(owner) || edge.To.IsDescendantOf(owner) {
					validOwner = true
					return false
				}
				return true
			})
			if !validOwner {
				return nil, fmt.Errorf("routing through other node's port")
			}
		}
	}

	ovgNodes := make([]*OVGNode, 0)
	ovgNodes = append(ovgNodes, centers[edge.From])
	ovgNodes = append(ovgNodes, nodesFromSourcePortToTargetPort...)
	ovgNodes = append(ovgNodes, centers[edge.To])

	return &Route{
		GEdge:    edge,
		OVGNodes: ovgNodes,
		FromPort: *treePath.SourcePortNode.Point,
		ToPort:   *treePath.TargetPortNode.Point,
	}, nil
}

// create the straight line or S shaped route between source and target ports
// return the ovg nodes along the way (including source and target port)
func routeInSShape(treePath TreeEdgePath) ([]*OVGNode, error) {
	sourceOrientationToTarget := treePath.SourceOrientationToTarget
	// Create the route in 3 steps
	// 1. Route from source port to source midpoint
	// 2. Route from source midpoint to target midpoint
	// 3. Route from target midpoint to target port
	//                  ┌───┐
	//                  │ T │
	//                  └─┬─┘
	//                    3
	//       ┌──────2─────┘
	//       1
	//     ┌─┴─┐
	//     │ S │
	//     └───┘
	current := treePath.SourcePortNode
	getAdjInDirection := func(currentOrientationToAdjacent geo.Orientation) *OVGNode {
		var closestAdjNodeInDirection *OVGNode
		for _, e := range current.Edges {
			adjNode := current.adjacent(e)
			switch currentOrientationToAdjacent {
			case geo.Left:
				// if current is Left of adjacent, we want the closest y-aligned adjacent node to the Right of current
				if current.Point.Y == adjNode.Point.Y && adjNode.Point.X > current.Point.X {
					if closestAdjNodeInDirection == nil || adjNode.Point.X < closestAdjNodeInDirection.Point.X {
						closestAdjNodeInDirection = adjNode
					}
				}
			case geo.Right:
				if current.Point.Y == adjNode.Point.Y && adjNode.Point.X < current.Point.X {
					if closestAdjNodeInDirection == nil || adjNode.Point.X > closestAdjNodeInDirection.Point.X {
						closestAdjNodeInDirection = adjNode
					}
				}
			case geo.Top:
				if current.Point.X == adjNode.Point.X && adjNode.Point.Y > current.Point.Y {
					if closestAdjNodeInDirection == nil || adjNode.Point.Y < closestAdjNodeInDirection.Point.Y {
						closestAdjNodeInDirection = adjNode
					}
				}
			default:
				if current.Point.X == adjNode.Point.X && adjNode.Point.Y < current.Point.Y {
					if closestAdjNodeInDirection == nil || adjNode.Point.Y > closestAdjNodeInDirection.Point.Y {
						closestAdjNodeInDirection = adjNode
					}
				}
			}
		}
		return closestAdjNodeInDirection
	}

	nodes := make([]*OVGNode, 0)
	nodes = append(nodes, treePath.SourcePortNode)

	// Step 1. source port to source midpoint
	for !nonNilEquals(current.Point, treePath.SourceMidpoint) {
		current = getAdjInDirection(sourceOrientationToTarget)
		if current == nil {
			return nil, invariant.New("couldn't find s shaped route (source port to source midpoint)")
		}
		nodes = append(nodes, current)
	}

	// Step 2. source midpoint to target midpoint
	var crossDirection geo.Orientation
	if sourceOrientationToTarget == geo.Left || sourceOrientationToTarget == geo.Right {
		if treePath.SourcePortNode.Point.Y < treePath.TargetPortNode.Point.Y {
			crossDirection = geo.Top
		} else {
			crossDirection = geo.Bottom
		}
	} else {
		if treePath.SourcePortNode.Point.X < treePath.TargetPortNode.Point.X {
			crossDirection = geo.Left
		} else {
			crossDirection = geo.Right
		}
	}

	for !nonNilEquals(current.Point, treePath.TargetMidpoint) {
		current = getAdjInDirection(crossDirection)
		if current == nil {
			return nil, invariant.New("couldn't find s shaped route (source midpoint to target midpoint)")
		}
		nodes = append(nodes, current)
	}

	// Step 3. target midpoint to target port
	for !nonNilEquals(current.Point, treePath.TargetPortNode.Point) {
		current = getAdjInDirection(sourceOrientationToTarget)
		if current == nil {
			return nil, invariant.New("couldn't find s shaped route (target midpoint to target port)")
		}
		nodes = append(nodes, current)
	}

	return nodes, nil
}

type RouteGenerationFlavor string

const (
	ShortestToLongest RouteGenerationFlavor = "ShortestToLongest"
	LongestToShortest RouteGenerationFlavor = "LongestToShortest"
	Default           RouteGenerationFlavor = "Default"
	TopDownLeftRight  RouteGenerationFlavor = "TopDownLeftRight"
)

// unboundedRouteWork is the guard of a routing stage that has no work budget
// of its own: it polls ctx at every step, with the location prefixed to its
// errors.
func unboundedRouteWork(ctx context.Context, location string) (*routeWorkGuard, error) {
	guard, err := newRouteWorkGuard(ctx, location, math.MaxUint64)
	if guard != nil {
		guard.pollAlways = true
	}
	return guard, err
}

func routeLine(ctx context.Context, g *layoutgraph.Graph, edge *layoutgraph.Edge, allEdges []*layoutgraph.Edge, routes []*Route) (*geo.Point, *geo.Point, float64, error) {
	guard, err := unboundedRouteWork(ctx, "EdgeRouting")
	if err != nil {
		return nil, nil, 0, err
	}
	return routeLineGuarded(g, edge, allEdges, routes, guard)
}

type straightLineResult struct {
	fromPort     *geo.Point
	toPort       *geo.Point
	geoCost      float64
	crossingCost float64
}

func (r straightLineResult) totalCost() float64 {
	return r.geoCost + r.crossingCost
}

func isAxisAlignedLine(from, to *geo.Point) bool {
	if from == nil || to == nil {
		return false
	}
	return from.X == to.X || from.Y == to.Y ||
		geo.PrecisionCompare(from.X, to.X, layoutgraph.AxisAlignmentTolerance) == 0 ||
		geo.PrecisionCompare(from.Y, to.Y, layoutgraph.AxisAlignmentTolerance) == 0
}

func routeLineGuarded(
	g *layoutgraph.Graph,
	edge *layoutgraph.Edge,
	allEdges []*layoutgraph.Edge,
	routes []*Route,
	guard workBudget,
) (*geo.Point, *geo.Point, float64, error) {
	res, _, err := routeLineBreakdownGuarded(g, edge, allEdges, routes, true, guard)
	if err != nil {
		return nil, nil, 0, err
	}
	return res.fromPort, res.toPort, res.totalCost(), nil
}

func routeLineBreakdownGuarded(
	g *layoutgraph.Graph,
	edge *layoutgraph.Edge,
	allEdges []*layoutgraph.Edge,
	routes []*Route,
	penalizeNonOrthogonal bool,
	guard workBudget,
) (straightLineResult, straightLineResult, error) {
	if err := guard.step(); err != nil {
		return straightLineResult{}, straightLineResult{}, err
	}
	fromOrientation := edge.From.Orientation(edge.To)
	if fromOrientation == geo.NONE {
		return straightLineResult{}, straightLineResult{}, layoutgraph.ErrInvalidCandidate
	}
	fromPorts := edge.From.PortsByOrientation(fromOrientation.GetOpposite())

	toOrientation := edge.To.Orientation(edge.From)
	if toOrientation == geo.NONE {
		return straightLineResult{}, straightLineResult{}, layoutgraph.ErrInvalidCandidate
	}
	toPorts := edge.To.PortsByOrientation(toOrientation.GetOpposite())

	fromPortEdges, err := portEdgesGuarded(layoutgraph.Edges(allEdges), edge.From, guard)
	if err != nil {
		return straightLineResult{}, straightLineResult{}, err
	}
	toPortEdges, err := portEdgesGuarded(layoutgraph.Edges(allEdges), edge.To, guard)
	if err != nil {
		return straightLineResult{}, straightLineResult{}, err
	}
	// we filter out the current edge here to keep the logic for arrowhead matching simpler
	filterEdge := func(portEdges []*layoutgraph.Edge) ([]*layoutgraph.Edge, error) {
		filteredEdges := make([]*layoutgraph.Edge, 0)
		for _, e := range portEdges {
			if err := guard.step(); err != nil {
				return nil, err
			}
			if e != edge {
				filteredEdges = append(filteredEdges, e)
			}
		}
		return filteredEdges, nil
	}
	for fromPort, portEdges := range fromPortEdges {
		filteredEdges, err := filterEdge(portEdges)
		if err != nil {
			return straightLineResult{}, straightLineResult{}, err
		}
		fromPortEdges[fromPort] = filteredEdges
	}
	for toPort, portEdges := range toPortEdges {
		filteredEdges, err := filterEdge(portEdges)
		if err != nil {
			return straightLineResult{}, straightLineResult{}, err
		}
		toPortEdges[toPort] = filteredEdges
	}

	fromNodeCenterPorts := make(map[geo.Point]bool)
	for _, centerPort := range edge.From.CenterPorts() {
		fromNodeCenterPorts[centerPort] = true
	}
	toNodeCenterPorts := make(map[geo.Point]bool)
	for _, centerPort := range edge.To.CenterPorts() {
		toNodeCenterPorts[centerPort] = true
	}
	sourceClusterNodes, targetClusterNodes, err := sourceAndTargetClusterNodesGuarded(g, edge.From, edge.To, guard)
	if err != nil {
		return straightLineResult{}, straightLineResult{}, err
	}

	var nonAncestors layoutgraph.Nodes
	if edge.SourceArrowheadLabel != nil || edge.TargetArrowheadLabel != nil {
		nonAncestors, err = filterEdgeAncestorsGuarded(edge, g.Nodes, guard)
		if err != nil {
			return straightLineResult{}, straightLineResult{}, err
		}
	}

	var positionedLabels []labeling.PositionedArrowheadLabel
	hasEndpointLabels := edge.SourceArrowheadLabel != nil || edge.TargetArrowheadLabel != nil
	if hasEndpointLabels {
		for i, e := range allEdges {
			if err := guard.step(); err != nil {
				return straightLineResult{}, straightLineResult{}, err
			}
			if e == edge {
				continue
			}
			var route []*geo.Point
			if routes != nil {
				route = routes[i].createSegmentEndpoints()
			} else {
				route = e.Points
			}
			if len(route) == 0 {
				continue
			}
			if err := guard.add(uint64(len(route))); err != nil {
				return straightLineResult{}, straightLineResult{}, err
			}
			if pal := labeling.PositionArrowheadLabel(e, false, route); pal != nil {
				positionedLabels = append(positionedLabels, *pal)
			}
			if pal := labeling.PositionArrowheadLabel(e, true, route); pal != nil {
				positionedLabels = append(positionedLabels, *pal)
			}
		}
	}

	// The same nearby obstacles cover all pairs of facing ports. Keep
	// complete edge lists above for port occupancy and endpoint labels.
	lineNodes := layoutgraph.Nodes(g.Nodes)
	var lineEdges []*layoutgraph.Edge
	var bounds layoutgraph.RouteBounds
	lineEdgesReady := false
	indexed := len(g.Nodes) >= layoutgraph.MinIndexedGridNodes && (edge.From.GridCell || edge.To.GridCell) && !hasEndpointLabels
	if indexed {
		bounds = layoutgraph.NewRouteBounds()
		for _, ports := range [][]geo.Point{fromPorts, toPorts} {
			for i := range ports {
				if err := guard.step(); err != nil {
					return straightLineResult{}, straightLineResult{}, err
				}
				bounds.Include(&ports[i])
			}
		}
		// A diagonal marker can extend beyond the port envelope.
		nodeBounds := bounds
		if edge.From.GridCell && edge.To.GridCell {
			for _, head := range []layoutgraph.Arrowhead{edge.SourceArrowhead, edge.TargetArrowhead} {
				length, height := edge.MarkerSize(head)
				reach := length + height/2 + 1
				nodeBounds.Left, nodeBounds.Top = min(nodeBounds.Left, bounds.Left-reach), min(nodeBounds.Top, bounds.Top-reach)
				nodeBounds.Right, nodeBounds.Bottom = max(nodeBounds.Right, bounds.Right+reach), max(nodeBounds.Bottom, bounds.Bottom+reach)
			}
		}
		lineNodes, err = nodeBounds.Nodes(g.Nodes, guard.step)
		if err != nil {
			return straightLineResult{}, straightLineResult{}, err
		}
	}
	bestCost := math.Inf(1)
	bestAxisCost := math.Inf(1)
	var best, bestAxis straightLineResult
	crossingCostLoaded := false
	crossingCost := 0.0

	// for each pair, place an edge, get the cost, but multiply it by some penalty factor for being non-orthogonal
	for fromI, fromPort := range fromPorts {
		if err := guard.step(); err != nil {
			return straightLineResult{}, straightLineResult{}, err
		}
		fromPortCost := 0.0
		// Note: remove fromPortEdges could be empty if there are no edges after filtering
		if fromPortEdges, has := fromPortEdges[fromPort]; has && len(fromPortEdges) > 0 {
			// we don't consider ports used by a duplicate edge
			duplicate, err := edgeHasDuplicateInGuarded(edge, fromPortEdges, guard)
			if err != nil {
				return straightLineResult{}, straightLineResult{}, err
			}
			if duplicate {
				// Edge case option: consider ports used by a duplicate edge, as long
				// as the pair of source and target ports are not both the same (e.g. 1/2 shared ok)
				continue
			}

			// if the port is to be shared, all the edges must match arrowheads
			allMatch := true
			for _, otherFromPortEdge := range fromPortEdges {
				if err := guard.step(); err != nil {
					return straightLineResult{}, straightLineResult{}, err
				}
				if otherFromPortEdge.From == edge.From {
					// other edge source arrow must match
					if edge.SourceArrowhead != otherFromPortEdge.SourceArrowhead {
						allMatch = false
						break
					}
				} else {
					// other edge target arrow must match
					if edge.SourceArrowhead != otherFromPortEdge.TargetArrowhead {
						allMatch = false
						break
					}
				}
			}
			if !allMatch {
				continue
			}

			// sharing a port with matching arrowheads is not ideal so other source ports should be preferred
			if edge.HasSourceArrow() {
				fromPortCost = maxSideLength(edge.From, fromOrientation) / 2.0
			}
		}

		for toI, toPort := range toPorts {
			if err := guard.step(); err != nil {
				return straightLineResult{}, straightLineResult{}, err
			}
			toPortCost := 0.0
			if toPortEdges, has := toPortEdges[toPort]; has && len(toPortEdges) > 0 {
				duplicate, err := edgeHasDuplicateInGuarded(edge, toPortEdges, guard)
				if err != nil {
					return straightLineResult{}, straightLineResult{}, err
				}
				if duplicate {
					continue
				}

				allMatch := true
				for _, otherToPortEdge := range toPortEdges {
					if err := guard.step(); err != nil {
						return straightLineResult{}, straightLineResult{}, err
					}
					if otherToPortEdge.To == edge.To {
						if edge.TargetArrowhead != otherToPortEdge.TargetArrowhead {
							allMatch = false
							break
						}
					} else {
						if edge.TargetArrowhead != otherToPortEdge.SourceArrowhead {
							allMatch = false
							break
						}
					}
				}
				if !allMatch {
					continue
				}

				toPortCost = maxSideLength(edge.To, toOrientation) / 2.0
			}

			edgeOption := layoutgraph.NewEdge(edge.From, edge.To)
			edgeOption.Points = []*geo.Point{&(fromPorts[fromI]), &(toPorts[toI])}

			// don't consider option if edge crosses over another node
			intersectsNode, err := routeIntersectsNodeGuarded(lineNodes, edgeOption, guard)
			if err != nil {
				return straightLineResult{}, straightLineResult{}, err
			}
			if intersectsNode {
				continue
			}

			// Only an unobstructed candidate needs crossing and overlap tests.
			if !lineEdgesReady {
				lineEdges = allEdges
				if indexed {
					lineEdges, err = bounds.Edges(allEdges, guard.step)
					if err != nil {
						return straightLineResult{}, straightLineResult{}, err
					}
				}
				lineEdges, err = filterEdge(lineEdges)
				if err != nil {
					return straightLineResult{}, straightLineResult{}, err
				}
				lineEdgesReady = true
			}
			otherEdges := lineEdges
			overlappingEdges, err := overlappingEdgesGuarded(&fromPorts[fromI], &toPorts[toI], otherEdges, guard)
			if err != nil {
				return straightLineResult{}, straightLineResult{}, err
			}
			if len(overlappingEdges) > 0 {
				canOverlap, err := edgeCanOverlapEdgesGuarded(edge, overlappingEdges, sourceClusterNodes, targetClusterNodes, guard)
				if err != nil {
					return straightLineResult{}, straightLineResult{}, err
				}
				if !canOverlap {
					continue
				}
			}

			if !crossingCostLoaded {
				crossingCost = g.CrossingCost()
				crossingCostLoaded = true
			}
			routeGeoCost, routeCrossingCost, err := estimateRouteCostBreakdownGuarded(layoutgraph.Edges(otherEdges), edgeOption, crossingCost, guard)
			if err != nil {
				return straightLineResult{}, straightLineResult{}, err
			}
			geoCost := fromPortCost + toPortCost + routeGeoCost
			axisAligned := isAxisAlignedLine(&fromPort, &toPort)

			if penalizeNonOrthogonal && !axisAligned {
				geoCost *= nonOrthogonalFactor
			}

			// skip straight edges with sharp angles with source or target node
			if hasSharpAngleToBorder(&fromPorts[fromI], &toPorts[toI], fromOrientation) {
				continue
			}
			if hasSharpAngleToBorder(&fromPorts[fromI], &toPorts[toI], toOrientation) {
				continue
			}

			// Reward lines that go through center
			if _, is := fromNodeCenterPorts[fromPort]; !is {
				geoCost += g.NonCenterPortCost()
			}
			if _, is := toNodeCenterPorts[toPort]; !is {
				geoCost += g.NonCenterPortCost()
			}

			for _, isTarget := range [2]bool{false, true} {
				if (isTarget && edge.TargetArrowheadLabel == nil) || (!isTarget && edge.SourceArrowheadLabel == nil) {
					continue
				}
				routePoints := []*geo.Point{&(fromPorts[fromI]), &(toPorts[toI])}
				pal := labeling.PositionArrowheadLabel(edge, isTarget, routePoints)
				labelCost, err := positionedArrowheadLabelCostGuarded(*pal, nonAncestors, positionedLabels, nil, otherEdges, guard)
				if err != nil {
					return straightLineResult{}, straightLineResult{}, err
				}
				geoCost += labelCost
			}

			cost := geoCost + routeCrossingCost
			cand := straightLineResult{
				fromPort:     &(fromPorts[fromI]),
				toPort:       &(toPorts[toI]),
				geoCost:      geoCost,
				crossingCost: routeCrossingCost,
			}
			// Axis scoring tolerates a pixel of drift. Even a slight slope
			// can put an arrowhead across a grid seam. Check both winners.
			if cost >= bestCost && (!axisAligned || cost >= bestAxisCost) {
				continue
			}
			if fromPort.X != toPort.X && fromPort.Y != toPort.Y && edge.From.GridCell && edge.To.GridCell {
				clear, err := gridLineMarkersClear(edge, &fromPort, &toPort, lineNodes, guard)
				if err != nil {
					return straightLineResult{}, straightLineResult{}, err
				}
				if !clear {
					continue
				}
			}
			if cost < bestCost {
				best = cand
				bestCost = cost
			}
			if axisAligned && cost < bestAxisCost {
				bestAxis = cand
				bestAxisCost = cost
			}
		}
	}

	if bestCost == math.Inf(1) {
		return straightLineResult{}, straightLineResult{}, layoutgraph.ErrInvalidCandidate
	}

	return best, bestAxis, nil
}

// return true if gEdge can overlap with the other edges provided
func edgeCanOverlapEdges(edge *layoutgraph.Edge, otherEdges []*layoutgraph.Edge, sourceClusterNodes, targetClusterNodes map[*layoutgraph.Node]bool) bool {
	if len(otherEdges) == 0 {
		return true
	}
	if edge.IsDirected() {
		return directedEdgesCanOverlap(edge, otherEdges)
	}
	if edge.TargetArrowheadLabel != nil || edge.SourceArrowheadLabel != nil || edge.MovingIcon.Footprint != 0 {
		return false
	}
	for _, e := range otherEdges {
		if e.TargetArrowheadLabel != nil || e.SourceArrowheadLabel != nil || e.MovingIcon.Footprint != 0 {
			return false
		}
		if !edge.EquivalentStyles(e) {
			return false
		}
	}

	isClusterEdge := false
	if len(sourceClusterNodes) > 0 {
		hasNonSourceClusterEdge := false
		for _, otherEdge := range otherEdges {
			_, isFromSourceCluster := sourceClusterNodes[otherEdge.From]
			_, isToSourceCluster := sourceClusterNodes[otherEdge.To]
			if !isFromSourceCluster && !isToSourceCluster {
				hasNonSourceClusterEdge = true
				break
			}
		}
		if !hasNonSourceClusterEdge {
			isClusterEdge = true
		}
	}
	if !isClusterEdge && len(targetClusterNodes) > 0 {
		hasNonTargetClusterEdge := false
		for _, otherEdge := range otherEdges {
			_, isFromTargetCluster := targetClusterNodes[otherEdge.From]
			_, isToTargetCluster := targetClusterNodes[otherEdge.To]
			if !isFromTargetCluster && !isToTargetCluster {
				hasNonTargetClusterEdge = true
				break
			}
		}
		if !hasNonTargetClusterEdge {
			isClusterEdge = true
		}
	}

	// TODO find a better solution for edge routing with labels. Shared edges with
	// labels require special handling unless they belong to clusters.

	// bidirectional / undirected edges can overlap as long as source/target arrowheads match and
	// if they are part of the same cluster or if all edges share a node
	// TODO support overlapping bidirectional edges with different source/target arrowheads.
	var allBidirectional, allUndirected bool
	allBidirectional = edge.IsBidirectional() && edge.OwnArrowheadsMatch()
	if allBidirectional {
		for _, otherEdge := range otherEdges {
			if !otherEdge.IsBidirectional() || !edge.MatchingArrowheads(otherEdge) {
				return false
			}
		}
	} else {
		allUndirected = edge.IsUndirected()
		if allUndirected {
			for _, otherEdge := range otherEdges {
				if !otherEdge.IsUndirected() {
					return false
				}
			}
		}
	}
	if !allBidirectional && !allUndirected {
		return false
	}

	hasTableCol := edge.HasTableColumn()
	if !hasTableCol {
		for _, otherEdge := range otherEdges {
			if otherEdge.HasTableColumn() {
				hasTableCol = true
				break
			}
		}
	}

	// Table-column endpoints identify individual rows rather than whole tables,
	// so bidirectional/undirected column edges may only share segments or ports
	// when every edge in the set shares the exact same (node, column) endpoint
	// without being parallel duplicates of one another.
	if hasTableCol {
		type columnEndpoint struct {
			node   *layoutgraph.Node
			hasCol bool
			col    int
		}
		edgeEnds := func(e *layoutgraph.Edge) (columnEndpoint, columnEndpoint) {
			a := columnEndpoint{node: e.From}
			if e.FromTableColumnIndex != nil {
				a.hasCol = true
				a.col = *e.FromTableColumnIndex
			}
			b := columnEndpoint{node: e.To}
			if e.ToTableColumnIndex != nil {
				b.hasCol = true
				b.col = *e.ToTableColumnIndex
			}
			return a, b
		}
		a1, b1 := edgeEnds(edge)
		counts := make(map[columnEndpoint]int, 4)
		counts[a1]++
		if b1 != a1 {
			counts[b1]++
		}
		for _, otherEdge := range otherEdges {
			a2, b2 := edgeEnds(otherEdge)
			if (a1 == a2 && b1 == b2) || (a1 == b2 && b1 == a2) {
				return false
			}
			counts[a2]++
			if b2 != a2 {
				counts[b2]++
			}
		}
		totalEdgeCount := len(otherEdges) + 1
		for _, count := range counts {
			if count == totalEdgeCount {
				return true
			}
		}
		return false
	}

	// Note: ovg_edge_router treats edges between tables columns as clusters so those are also included here
	// if edges are of the same cluster, bidirectional / undirected edges can overlap
	if isClusterEdge {
		return true
	}

	// Note: assuming no self-loops here (node appears once per edge)
	nodeCounts := make(map[*layoutgraph.Node]int)
	nodeCounts[edge.From]++
	nodeCounts[edge.To]++
	for _, otherEdge := range otherEdges {
		nodeCounts[otherEdge.From]++
		nodeCounts[otherEdge.To]++
	}
	// if all edges are connected to a shared node, then they can overlap without it becoming unclear which nodes are connected
	hasSharedNode := false
	totalEdgeCount := len(otherEdges) + 1
	for _, count := range nodeCounts {
		if count == totalEdgeCount {
			hasSharedNode = true
			break
		}
	}
	return hasSharedNode
}

func sameOptionalInt(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func sameDirectedSource(a, b *layoutgraph.Edge) bool {
	return a.From == b.From && sameOptionalInt(a.FromTableColumnIndex, b.FromTableColumnIndex)
}

func sameDirectedTarget(a, b *layoutgraph.Edge) bool {
	return a.To == b.To && sameOptionalInt(a.ToTableColumnIndex, b.ToTableColumnIndex)
}

// At a crossing of A→Y and B→X, A→X can share each wire separately.
// Turning from one onto the other can hide the entire connection. Track
// mixed directions while collecting occupants, then charge the bend only
// if the ordinary sharing check would otherwise make it free.
func mixesDirectedFans(edge *layoutgraph.Edge, occupied []*layoutgraph.Edge, next *layoutgraph.Edge) bool {
	return len(occupied) > 0 && edge.IsDirected() && sameDirectedSource(edge, next) != sameDirectedSource(edge, occupied[0])
}

// Directed edges may share a segment when their styles and arrowheads agree and
// they form a fan-in or fan-out (sharing exactly one endpoint, not both — exact
// parallel duplicates must remain distinct). Each existing edge is examined once.
func directedEdgesCanOverlap(edge *layoutgraph.Edge, others []*layoutgraph.Edge) bool {
	if edge.TargetArrowheadLabel != nil || edge.SourceArrowheadLabel != nil || edge.MovingIcon.Footprint != 0 {
		return false
	}
	for _, other := range others {
		if !other.IsDirected() || sameDirectedSource(edge, other) == sameDirectedTarget(edge, other) ||
			edge.SourceArrowhead != other.SourceArrowhead || edge.TargetArrowhead != other.TargetArrowhead ||
			other.SourceArrowheadLabel != nil || other.TargetArrowheadLabel != nil ||
			other.MovingIcon.Footprint != 0 || !edge.EquivalentStyles(other) {
			return false
		}
	}
	return true
}

func isVerticalOrHorizontalOverlap(start, end, otherStart, otherEnd *geo.Point) bool {
	bothVertical := start.X == end.X && otherStart.X == otherEnd.X
	bothHorizontal := start.Y == end.Y && otherStart.Y == otherEnd.Y
	if bothVertical || bothHorizontal {
		if intersects(otherStart, otherEnd, start, end) {
			return true
		}
	}
	return false
}

// if orientation is on a corner return whichever side is longer
func maxSideLength(node *layoutgraph.Node, orientation geo.Orientation) float64 {
	switch {
	case orientation == geo.Top || orientation == geo.Bottom:
		return node.Width
	case orientation == geo.Left || orientation == geo.Right:
		return node.Height
	default:
		return math.Max(node.Width, node.Height)
	}
}

// | Consider straight edge alternatives for each edge.
// | For each edge we consider each pair of ports between the source and target nodes.
// | By default we don't consider an alternative if it uses an occupied port, but a port can be shared if:
// |   (1) it is not used by a duplicate edge, and (2) the edge and all edges at the port have matching arrowheads
//
// | Edge case: if there are more duplicate edges than ports, we end up running out of alternatives.
// |   we could allow duplicate edges to share ports as long as they're not the same pair
// |      (in which case we wouldn't run out of options until there are more duplicates than port pairs)
type straightEdgeFallbackChange struct {
	edge   *layoutgraph.Edge
	points []*geo.Point
}

type straightEdgeFallbackRollback struct {
	graph         *layoutgraph.Graph
	costs         layoutgraph.RoutingCostState
	costsCaptured bool
	firstChange   straightEdgeFallbackChange
	hasChange     bool
	moreChanges   []straightEdgeFallbackChange
}

func (rollback *straightEdgeFallbackRollback) captureCosts(graph *layoutgraph.Graph) {
	if rollback.costsCaptured {
		return
	}
	rollback.graph = graph
	rollback.costs = graph.RoutingCosts()
	rollback.costsCaptured = true
}

func (rollback *straightEdgeFallbackRollback) record(edge *layoutgraph.Edge, points []*geo.Point) {
	change := straightEdgeFallbackChange{edge: edge, points: points}
	if !rollback.hasChange {
		rollback.firstChange = change
		rollback.hasChange = true
		return
	}
	rollback.moreChanges = append(rollback.moreChanges, change)
}

func (rollback *straightEdgeFallbackRollback) restore() {
	for index := len(rollback.moreChanges) - 1; index >= 0; index-- {
		change := rollback.moreChanges[index]
		change.edge.Points = change.points
	}
	if rollback.hasChange {
		rollback.firstChange.edge.Points = rollback.firstChange.points
	}
	if rollback.costsCaptured {
		rollback.graph.RestoreRoutingCosts(rollback.costs)
	}
}

func isStraightEdgeFallbackCandidate(edge *layoutgraph.Edge, clusterNodes map[*layoutgraph.Node]bool, isTreeEdge map[*layoutgraph.Edge]bool) bool {
	if _, has := clusterNodes[edge.From]; has {
		return false
	}
	if _, has := clusterNodes[edge.To]; has {
		return false
	}
	if _, is := isTreeEdge[edge]; is {
		return false
	}
	if edge.From.Hierarchy != nil {
		return false
	}
	return !edge.HasTableColumn()
}

func StraightEdgesFallback(ctx context.Context, g *layoutgraph.Graph) error {
	guard, err := unboundedRouteWork(ctx, "EdgeRouting")
	if err != nil {
		return err
	}

	clusterNodes := make(map[*layoutgraph.Node]bool)
	for _, cluster := range g.Clusters {
		if err := guard.step(); err != nil {
			return err
		}
		for _, cn := range cluster.Nodes {
			if err := guard.step(); err != nil {
				return err
			}
			clusterNodes[cn] = true
		}
	}
	isTreeEdge := g.TreeEdgeMap()
	g.AddIsolatedTreeEdges(isTreeEdge)
	for index, edge := range g.Edges {
		if err := guard.step(); err != nil {
			return err
		}
		if !isStraightEdgeFallbackCandidate(edge, clusterNodes, isTreeEdge) {
			continue
		}
		return straightEdgesFallbackFrom(g, clusterNodes, isTreeEdge, index, guard)
	}
	return nil
}

func straightEdgesFallbackFrom(
	g *layoutgraph.Graph,
	clusterNodes map[*layoutgraph.Node]bool,
	isTreeEdge map[*layoutgraph.Edge]bool,
	firstIndex int,
	guard *routeWorkGuard,
) error {
	var rollback straightEdgeFallbackRollback
	rollback.captureCosts(g)
	complete := false
	defer func() {
		if !complete {
			rollback.restore()
		}
	}()

	for offset, edge := range g.Edges[firstIndex:] {
		if offset != 0 {
			if err := guard.step(); err != nil {
				return err
			}
			if !isStraightEdgeFallbackCandidate(edge, clusterNodes, isTreeEdge) {
				continue
			}
		}
		originalPoints := edge.Points
		changed, err := tryStraightEdgeFallbackGuarded(g, edge, guard)
		if changed {
			rollback.record(edge, originalPoints)
		}
		if err != nil {
			return err
		}
	}
	if err := guard.finish(); err != nil {
		return err
	}
	complete = true
	return nil
}

// true if angle between line and border (based on orientation) is less than min angle
func hasSharpAngleToBorder(fromPoint, toPoint *geo.Point, orientation geo.Orientation) bool {
	switch {
	case orientation == geo.Top || orientation == geo.Bottom:
		// border is to bottom
		//    \       /
		//     \ ok  /
		//      \   /
		//  min˚ \ / min˚
		// =====border====
		//  min˚ / \ min˚
		//      /   \
		//     / ok  \
		// border is to top
		dx := toPoint.X - fromPoint.X
		dy := toPoint.Y - fromPoint.Y
		angle := math.Abs(180 * math.Atan2(dy, dx) / math.Pi)
		if angle > 90 {
			angle = 180 - angle
		}
		return angle < minStraightEdgeAngle
	case orientation == geo.Left || orientation == geo.Right:
		//    border
		//   \  ||  /
		//    \˚||˚/
		//right\||/ left
		// ok  /||\  ok
		//    / || \
		//   / ˚||˚ \
		dx := toPoint.X - fromPoint.X
		dy := toPoint.Y - fromPoint.Y
		angle := math.Abs(180 * math.Atan2(dx, dy) / math.Pi)
		if angle > 90 {
			angle = 180 - angle
		}
		return angle < minStraightEdgeAngle
	}
	return false
}

func ReorderDuplicates(ctx context.Context, g *layoutgraph.Graph) error {
	guard, err := unboundedRouteWork(ctx, "ReorderDuplicates")
	if err != nil {
		return err
	}
	type routeSnapshot struct {
		edge   *layoutgraph.Edge
		points []*geo.Point
		values []*geo.Point
	}
	snapshots := make([]routeSnapshot, 0, len(g.Edges))
	seen := make(map[*layoutgraph.Edge]struct{}, len(g.Edges))
	for _, edge := range g.Edges {
		if _, ok := seen[edge]; ok {
			continue
		}
		seen[edge] = struct{}{}
		snapshots = append(snapshots, routeSnapshot{
			edge:   edge,
			points: edge.Points,
			values: append([]*geo.Point(nil), edge.Points...),
		})
	}
	complete := false
	defer func() {
		if complete {
			return
		}
		for _, snapshot := range snapshots {
			copy(snapshot.points, snapshot.values)
			snapshot.edge.Points = snapshot.points
		}
	}()
	if err := reorderDuplicatesInEdgesGuarded(g.Edges, guard); err != nil {
		return err
	}
	complete = true
	return nil
}

func Crosshatch(ctx context.Context, g *layoutgraph.Graph) error {
	return crosshatchWithWorkLimit(ctx, g, maxRouteStageWorkUnits)
}

func crosshatchWithWorkLimit(ctx context.Context, g *layoutgraph.Graph, workLimit uint64) error {
	return runAtomicRouteStage(ctx, "Crosshatch", g, nil, workLimit, func(guard *routeWorkGuard) error {
		vessels := make([]*layoutgraph.Node, 0, len(g.Clusters))
		for vessel := range g.Clusters {
			if err := guard.step(); err != nil {
				return err
			}
			vessels = append(vessels, vessel)
		}
		layoutgraph.SortNodesByID(vessels)
		for _, vessel := range vessels {
			if err := guard.step(); err != nil {
				return err
			}
			cluster := g.Clusters[vessel]
			if cluster == nil {
				return invariant.New("nil cluster while crosshatching routes")
			}
			externalEdges, err := externalEdgesForClusterGuarded(cluster, guard)
			if err != nil {
				return err
			}
			if len(externalEdges) < 2 {
				continue
			}

			pureContainer, err := isPureClusterContainer(g, cluster, cluster.Container, guard)
			if err != nil {
				return err
			}
			clusterSet := make(map[*layoutgraph.Node]struct{}, len(cluster.Nodes))
			for _, node := range cluster.Nodes {
				if err := guard.step(); err != nil {
					return err
				}
				if node != nil {
					clusterSet[node] = struct{}{}
				}
			}
			pairCounts, err := countClusterExternalPairsGuarded(clusterSet, externalEdges, guard)
			if err != nil {
				return err
			}

			// Evaluate complete facing K_{m,n} fans before per-port shared-port
			// fans so an obstructed or crossing-increasing facing bipartite fan
			// aborts cleanly as a whole instead of having Pass 1 convert half of
			// its ports to diagonals first.
			claimedEdges, err := crosshatchFacingBipartiteSidesGuarded(g, cluster, clusterSet, pureContainer, externalEdges, pairCounts, guard)
			if err != nil {
				return err
			}

			portToEdges, err := groupEdgesByClusterPortGuarded(cluster, externalEdges, guard)
			if err != nil {
				return err
			}
			ports := make([]geo.Point, 0, len(portToEdges))
			for port := range portToEdges {
				if err := guard.step(); err != nil {
					return err
				}
				ports = append(ports, port)
			}
			sort.Slice(ports, func(i, j int) bool {
				if ports[i].X != ports[j].X {
					return ports[i].X < ports[j].X
				}
				return ports[i].Y < ports[j].Y
			})

			type queuedSideGroup struct {
				side  clusterRelativeSide
				edges []*layoutgraph.Edge
			}
			var queuedGroups []queuedSideGroup
			var eligibleBySide [4]map[*layoutgraph.Edge]bool
			for _, port := range ports {
				if err := guard.step(); err != nil {
					return err
				}
				entries := portToEdges[port]
				if len(entries) < 2 {
					continue
				}
				sideGroups, err := crosshatchEligibleSideGroupsGuarded(cluster, clusterSet, pureContainer, entries, pairCounts, claimedEdges, guard)
				if err != nil {
					return err
				}
				for _, sg := range sideGroups {
					queuedGroups = append(queuedGroups, queuedSideGroup{side: sg.side, edges: sg.edges})
					if eligibleBySide[sg.side] == nil {
						eligibleBySide[sg.side] = make(map[*layoutgraph.Edge]bool, len(sg.edges))
					}
					for _, edge := range sg.edges {
						if err := guard.step(); err != nil {
							return err
						}
						eligibleBySide[sg.side][edge] = true
					}
				}
			}
			for _, qg := range queuedGroups {
				if err := convertCrosshatchGroupGuarded(g, qg.edges, eligibleBySide[qg.side], guard); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func crosshatchEdgeDisqualified(edge *layoutgraph.Edge) bool {
	return edge == nil || edge.From == nil || edge.To == nil ||
		edge.HasTableColumn() || edge.Label != nil ||
		edge.SourceArrowheadLabel != nil || edge.TargetArrowheadLabel != nil ||
		edge.MovingIcon.Footprint != 0
}

func countClusterExternalPairsGuarded(
	clusterSet map[*layoutgraph.Node]struct{},
	externalEdges []*layoutgraph.Edge,
	guard *routeWorkGuard,
) (map[unorderedNodePair]int, error) {
	pairCounts := make(map[unorderedNodePair]int, len(externalEdges))
	for _, edge := range externalEdges {
		if err := guard.step(); err != nil {
			return nil, err
		}
		if edge == nil || edge.From == nil || edge.To == nil {
			continue
		}
		var clusterNode, externalNode *layoutgraph.Node
		if _, ok := clusterSet[edge.From]; ok {
			clusterNode, externalNode = edge.From, edge.To
		} else if _, ok := clusterSet[edge.To]; ok {
			clusterNode, externalNode = edge.To, edge.From
		} else {
			continue
		}
		if _, bothInCluster := clusterSet[externalNode]; bothInCluster {
			continue
		}
		pairCounts[makeUnorderedNodePair(clusterNode, externalNode)]++
	}
	return pairCounts, nil
}

// crosshatchFacingBipartiteSidesGuarded converts complete bipartite edge fans
// between a multi-node cluster and >=2 external targets positioned strictly on
// one facing side of the cluster (above/below a Row cluster, left/right of a
// Column cluster). It returns the set of edges belonging to any recognized
// complete facing K_{m,n} fan (whether committed or aborted) so the shared-port
// pass never partially converts a rejected bipartite fan.
func crosshatchFacingBipartiteSidesGuarded(
	g *layoutgraph.Graph,
	cluster *layoutgraph.Cluster,
	clusterSet map[*layoutgraph.Node]struct{},
	pureContainer bool,
	externalEdges []*layoutgraph.Edge,
	pairCounts map[unorderedNodePair]int,
	guard *routeWorkGuard,
) (map[*layoutgraph.Edge]bool, error) {
	if cluster == nil || len(cluster.Nodes) < 2 || len(externalEdges) < 4 {
		return nil, nil
	}
	var horizontal bool
	switch cluster.Arrangement {
	case layoutgraph.Row:
		horizontal = true
	case layoutgraph.Column:
		horizontal = false
	default:
		return nil, nil
	}

	minFlow := math.Inf(1)
	maxFlow := math.Inf(-1)
	for _, node := range cluster.Nodes {
		if err := guard.step(); err != nil {
			return nil, err
		}
		if node == nil || node.TopLeft == nil {
			return nil, nil
		}
		if horizontal {
			minFlow = math.Min(minFlow, node.TopLeft.Y)
			maxFlow = math.Max(maxFlow, node.TopLeft.Y+node.Height)
		} else {
			minFlow = math.Min(minFlow, node.TopLeft.X)
			maxFlow = math.Max(maxFlow, node.TopLeft.X+node.Width)
		}
	}

	entries := make([]clusterPortEdge, 0, len(externalEdges))
	for _, edge := range externalEdges {
		if err := guard.step(); err != nil {
			return nil, err
		}
		if crosshatchEdgeDisqualified(edge) {
			continue
		}
		crossesContainer, err := crossesDisallowedContainerBoundaryGuarded(cluster, pureContainer, edge, guard)
		if err != nil {
			return nil, err
		}
		if crossesContainer {
			continue
		}
		var clusterNode, externalNode *layoutgraph.Node
		if _, ok := clusterSet[edge.From]; ok {
			clusterNode, externalNode = edge.From, edge.To
		} else if _, ok := clusterSet[edge.To]; ok {
			clusterNode, externalNode = edge.To, edge.From
		} else {
			continue
		}
		if externalNode.TopLeft == nil {
			continue
		}
		if _, bothInCluster := clusterSet[externalNode]; bothInCluster {
			continue
		}
		if pairCounts[makeUnorderedNodePair(clusterNode, externalNode)] > 1 {
			continue
		}
		entries = append(entries, clusterPortEdge{
			edge:         edge,
			clusterNode:  clusterNode,
			externalNode: externalNode,
		})
	}

	var sideNeg, sidePos []clusterPortEdge
	for _, entry := range entries {
		if err := guard.step(); err != nil {
			return nil, err
		}
		ext := entry.externalNode
		if horizontal {
			if ext.TopLeft.Y+ext.Height < minFlow {
				sideNeg = append(sideNeg, entry)
			} else if ext.TopLeft.Y > maxFlow {
				sidePos = append(sidePos, entry)
			}
		} else {
			if ext.TopLeft.X+ext.Width < minFlow {
				sideNeg = append(sideNeg, entry)
			} else if ext.TopLeft.X > maxFlow {
				sidePos = append(sidePos, entry)
			}
		}
	}

	var claimed map[*layoutgraph.Edge]bool
	applySide := func(sideEntries []clusterPortEdge) error {
		if len(sideEntries) < 4 {
			return nil
		}
		targets := make(map[*layoutgraph.Node]struct{})
		perCluster := make(map[*layoutgraph.Node]int, len(cluster.Nodes))
		for _, entry := range sideEntries {
			if err := guard.step(); err != nil {
				return err
			}
			targets[entry.externalNode] = struct{}{}
			perCluster[entry.clusterNode]++
		}
		if len(targets) < 2 || len(perCluster) != len(cluster.Nodes) {
			return nil
		}
		for _, node := range cluster.Nodes {
			if err := guard.step(); err != nil {
				return err
			}
			if perCluster[node] != len(targets) {
				return nil
			}
		}
		if claimed == nil {
			claimed = make(map[*layoutgraph.Edge]bool, len(sideEntries))
		}
		for _, entry := range sideEntries {
			if err := guard.step(); err != nil {
				return err
			}
			claimed[entry.edge] = true
		}
		// Require every edge in the facing K_{m,n} fan to have a clear straight
		// line of sight so an obstructed corridor never converts only part of the fan.
		type straightPlan struct {
			edge       *layoutgraph.Edge
			fromBorder *geo.Point
			toBorder   *geo.Point
		}
		plans := make([]straightPlan, 0, len(sideEntries))
		for _, entry := range sideEntries {
			if err := guard.step(); err != nil {
				return err
			}
			fromCenter := &geo.Point{
				X: entry.edge.From.TopLeft.X + entry.edge.From.Width/2,
				Y: entry.edge.From.TopLeft.Y + entry.edge.From.Height/2,
			}
			toCenter := &geo.Point{
				X: entry.edge.To.TopLeft.X + entry.edge.To.Width/2,
				Y: entry.edge.To.TopLeft.Y + entry.edge.To.Height/2,
			}
			fromBorder := findLineBorderIntersection(fromCenter, toCenter, entry.edge.From)
			toBorder := findLineBorderIntersection(toCenter, fromCenter, entry.edge.To)
			if fromBorder == nil || toBorder == nil {
				return nil
			}
			intersects, err := straightLineIntersectsNonAncestorNodesGuarded(g, entry.edge, fromBorder, toBorder, guard)
			if err != nil {
				return err
			}
			if intersects {
				return nil
			}
			plans = append(plans, straightPlan{edge: entry.edge, fromBorder: fromBorder, toBorder: toBorder})
		}
		sideSet := make(map[*layoutgraph.Edge]bool, len(plans))
		for _, plan := range plans {
			if err := guard.step(); err != nil {
				return err
			}
			sideSet[plan.edge] = true
		}
		var oldUnrelated, newUnrelated int64
		for _, plan := range plans {
			oldC, err := countUnrelatedRouteCrossingsGuarded(g, plan.edge, plan.edge.Points, sideSet, guard)
			if err != nil {
				return err
			}
			newC, err := countUnrelatedRouteCrossingsGuarded(g, plan.edge, []*geo.Point{plan.fromBorder, plan.toBorder}, sideSet, guard)
			if err != nil {
				return err
			}
			oldUnrelated += oldC
			newUnrelated += newC
		}
		if newUnrelated > oldUnrelated {
			return nil
		}
		for _, plan := range plans {
			if err := guard.finish(); err != nil {
				return err
			}
			plan.edge.Points = []*geo.Point{plan.fromBorder, plan.toBorder}
			if err := guard.finish(); err != nil {
				return err
			}
		}
		return nil
	}

	if err := applySide(sideNeg); err != nil {
		return nil, err
	}
	if err := applySide(sidePos); err != nil {
		return nil, err
	}
	return claimed, nil
}

type clusterPortEdge struct {
	edge         *layoutgraph.Edge
	clusterNode  *layoutgraph.Node
	externalNode *layoutgraph.Node
}

type unorderedNodePair struct {
	first, second *layoutgraph.Node
}

func makeUnorderedNodePair(a, b *layoutgraph.Node) unorderedNodePair {
	if a != nil && b != nil && b.ID < a.ID {
		return unorderedNodePair{first: b, second: a}
	}
	return unorderedNodePair{first: a, second: b}
}

// isPureClusterContainer reports whether container holds only visible members
// of cluster (including inspecting inside any invisible wrapper sub-containers)
// and has no container edges or icon. A pure cluster container acts as a visual
// group box around a symmetric bipartite fan, whereas mixed containers hold
// other nodes and sibling edges whose framing would be broken by stray diagonal
// rays crossing the border.
func isPureClusterContainer(g *layoutgraph.Graph, cluster *layoutgraph.Cluster, container *layoutgraph.Node, guard *routeWorkGuard) (bool, error) {
	if g == nil || cluster == nil || container == nil || cluster.Container != container {
		return false, nil
	}
	if len(container.Edges) > 0 || container.Icon != nil {
		return false, nil
	}
	children := g.Containers[container]
	if len(children) == 0 {
		return false, nil
	}
	stack := make([]*layoutgraph.Node, len(children))
	copy(stack, children)
	hasVisibleMember := false
	for len(stack) > 0 {
		if err := guard.step(); err != nil {
			return false, err
		}
		child := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if child == nil {
			continue
		}
		if child.IsInvisible {
			if grandChildren := g.Containers[child]; len(grandChildren) > 0 {
				stack = append(stack, grandChildren...)
			}
			continue
		}
		if child.Cluster != cluster {
			return false, nil
		}
		hasVisibleMember = true
	}
	return hasVisibleMember, nil
}

// crossesDisallowedContainerBoundaryGuarded reports whether edge crosses any
// visible container boundary other than a pure cluster container wrapping
// cluster itself.
func crossesDisallowedContainerBoundaryGuarded(cluster *layoutgraph.Cluster, pureContainer bool, edge *layoutgraph.Edge, guard *routeWorkGuard) (bool, error) {
	if edge == nil || edge.From == nil || edge.To == nil {
		return false, nil
	}
	if edge.From.Container == edge.To.Container {
		return false, nil
	}
	fromAncs := make(map[*layoutgraph.Node]struct{}, 4)
	for cur := edge.From.Container; cur != nil; cur = cur.Container {
		if err := guard.step(); err != nil {
			return false, err
		}
		fromAncs[cur] = struct{}{}
	}
	var lca *layoutgraph.Node
	for cur := edge.To.Container; cur != nil; cur = cur.Container {
		if err := guard.step(); err != nil {
			return false, err
		}
		if _, ok := fromAncs[cur]; ok {
			lca = cur
			break
		}
		if !cur.IsInvisible && !(pureContainer && cur == cluster.Container) {
			return true, nil
		}
	}
	for cur := edge.From.Container; cur != nil && cur != lca; cur = cur.Container {
		if err := guard.step(); err != nil {
			return false, err
		}
		if !cur.IsInvisible && !(pureContainer && cur == cluster.Container) {
			return true, nil
		}
	}
	return false, nil
}

type clusterRelativeSide uint8

const (
	clusterSideTop clusterRelativeSide = iota
	clusterSideBottom
	clusterSideLeft
	clusterSideRight
)

type crosshatchSideGroup struct {
	side  clusterRelativeSide
	edges []*layoutgraph.Edge
}

func externalSideOfClusterBox(minX, minY, maxX, maxY float64, ext *layoutgraph.Node) clusterRelativeSide {
	eMinX, eMaxX := ext.TopLeft.X, ext.TopLeft.X+ext.Width
	eMinY, eMaxY := ext.TopLeft.Y, ext.TopLeft.Y+ext.Height
	sepTop := minY - eMaxY
	sepBottom := eMinY - maxY
	sepLeft := minX - eMaxX
	sepRight := eMinX - maxX
	bestSep := sepTop
	bestSide := clusterSideTop
	if sepBottom > bestSep {
		bestSep = sepBottom
		bestSide = clusterSideBottom
	}
	if sepLeft > bestSep {
		bestSep = sepLeft
		bestSide = clusterSideLeft
	}
	if sepRight > bestSep {
		bestSep = sepRight
		bestSide = clusterSideRight
	}
	if bestSep > 0 {
		return bestSide
	}
	dx := (eMinX+eMaxX)/2 - (minX+maxX)/2
	dy := (eMinY+eMaxY)/2 - (minY+maxY)/2
	if math.Abs(dx) >= math.Abs(dy) {
		if dx < 0 {
			return clusterSideLeft
		}
		return clusterSideRight
	}
	if dy < 0 {
		return clusterSideTop
	}
	return clusterSideBottom
}

// crosshatchEligibleSideGroupsGuarded filters a shared cluster-port fan to
// unlabeled, non-table, non-annotated, same-container-boundary edges without
// cluster-wide parallel/opposite duplicates or facing-bipartite claims, then
// partitions them by the external node's side of the cluster bounding box and
// retains only sides with >= 2 distinct external targets.
func crosshatchEligibleSideGroupsGuarded(
	cluster *layoutgraph.Cluster,
	clusterSet map[*layoutgraph.Node]struct{},
	pureContainer bool,
	entries []clusterPortEdge,
	pairCounts map[unorderedNodePair]int,
	claimedEdges map[*layoutgraph.Edge]bool,
	guard *routeWorkGuard,
) ([]crosshatchSideGroup, error) {
	if cluster == nil || len(entries) < 2 {
		return nil, nil
	}
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, node := range cluster.Nodes {
		if err := guard.step(); err != nil {
			return nil, err
		}
		if node == nil || node.TopLeft == nil {
			return nil, nil
		}
		minX = math.Min(minX, node.TopLeft.X)
		minY = math.Min(minY, node.TopLeft.Y)
		maxX = math.Max(maxX, node.TopLeft.X+node.Width)
		maxY = math.Max(maxY, node.TopLeft.Y+node.Height)
	}
	var buckets [4][]clusterPortEdge
	for _, entry := range entries {
		if err := guard.step(); err != nil {
			return nil, err
		}
		if crosshatchEdgeDisqualified(entry.edge) || entry.externalNode == nil || entry.externalNode.TopLeft == nil {
			continue
		}
		if claimedEdges[entry.edge] {
			continue
		}
		if _, inCluster := clusterSet[entry.externalNode]; inCluster || entry.externalNode == entry.clusterNode {
			continue
		}
		if pairCounts[makeUnorderedNodePair(entry.clusterNode, entry.externalNode)] > 1 {
			continue
		}
		crosses, err := crossesDisallowedContainerBoundaryGuarded(cluster, pureContainer, entry.edge, guard)
		if err != nil {
			return nil, err
		}
		if crosses {
			continue
		}
		side := externalSideOfClusterBox(minX, minY, maxX, maxY, entry.externalNode)
		buckets[side] = append(buckets[side], entry)
	}
	var groups []crosshatchSideGroup
	for side := range buckets {
		bucket := buckets[side]
		if len(bucket) < 2 {
			continue
		}
		externalNodes := make(map[*layoutgraph.Node]struct{}, len(bucket))
		group := make([]*layoutgraph.Edge, 0, len(bucket))
		for _, entry := range bucket {
			if err := guard.step(); err != nil {
				return nil, err
			}
			externalNodes[entry.externalNode] = struct{}{}
			group = append(group, entry.edge)
		}
		if len(externalNodes) >= 2 {
			groups = append(groups, crosshatchSideGroup{
				side:  clusterRelativeSide(side),
				edges: group,
			})
		}
	}
	return groups, nil
}

// convertCrosshatchGroupGuarded validates every edge in a same-side shared-port
// fan before committing any straight-line conversion, so an obstructed edge
// never leaves a single port fan half-diagonal and half-orthogonal.
func convertCrosshatchGroupGuarded(g *layoutgraph.Graph, edges []*layoutgraph.Edge, fanSet map[*layoutgraph.Edge]bool, guard *routeWorkGuard) error {
	type plannedStraight struct {
		edge       *layoutgraph.Edge
		fromBorder *geo.Point
		toBorder   *geo.Point
	}
	plans := make([]plannedStraight, 0, len(edges))
	for _, edge := range edges {
		if err := guard.step(); err != nil {
			return err
		}
		if edge == nil || edge.From == nil || edge.To == nil || edge.From.TopLeft == nil || edge.To.TopLeft == nil {
			return invariant.New("invalid edge while crosshatching routes")
		}
		fromCenter := &geo.Point{
			X: edge.From.TopLeft.X + edge.From.Width/2,
			Y: edge.From.TopLeft.Y + edge.From.Height/2,
		}
		toCenter := &geo.Point{
			X: edge.To.TopLeft.X + edge.To.Width/2,
			Y: edge.To.TopLeft.Y + edge.To.Height/2,
		}
		fromBorder := findLineBorderIntersection(fromCenter, toCenter, edge.From)
		toBorder := findLineBorderIntersection(toCenter, fromCenter, edge.To)
		if fromBorder == nil || toBorder == nil {
			return nil
		}
		intersects, err := straightLineIntersectsNonAncestorNodesGuarded(g, edge, fromBorder, toBorder, guard)
		if err != nil {
			return err
		}
		if intersects {
			return nil
		}
		oldCrossings, err := countUnrelatedRouteCrossingsGuarded(g, edge, edge.Points, fanSet, guard)
		if err != nil {
			return err
		}
		newCrossings, err := countUnrelatedRouteCrossingsGuarded(g, edge, []*geo.Point{fromBorder, toBorder}, fanSet, guard)
		if err != nil {
			return err
		}
		if newCrossings > oldCrossings {
			return nil
		}
		plans = append(plans, plannedStraight{edge: edge, fromBorder: fromBorder, toBorder: toBorder})
	}
	for _, plan := range plans {
		if err := guard.finish(); err != nil {
			return err
		}
		plan.edge.Points = []*geo.Point{plan.fromBorder, plan.toBorder}
		if err := guard.finish(); err != nil {
			return err
		}
	}
	return nil
}

func externalEdgesForClusterGuarded(cluster *layoutgraph.Cluster, guard *routeWorkGuard) ([]*layoutgraph.Edge, error) {
	var externalEdges []*layoutgraph.Edge
	for _, edgeAbduction := range cluster.EdgeAbductions {
		if err := guard.step(); err != nil {
			return nil, err
		}
		if edgeAbduction == nil || edgeAbduction.Edge == nil {
			return nil, invariant.New("nil cluster edge abduction while crosshatching routes")
		}
		if edgeAbduction.Edge.IsInvisible {
			continue
		}
		externalEdges = append(externalEdges, edgeAbduction.Edge)
	}
	return externalEdges, nil
}

func groupEdgesByClusterPortGuarded(cluster *layoutgraph.Cluster, edges []*layoutgraph.Edge, guard *routeWorkGuard) (map[geo.Point][]clusterPortEdge, error) {
	portToEdges := make(map[geo.Point][]clusterPortEdge)

	for _, edge := range edges {
		if err := guard.step(); err != nil {
			return nil, err
		}
		if edge == nil {
			return nil, invariant.New("nil edge while grouping cluster ports")
		}
		// Find which cluster node this edge connects to and get the port
		var clusterPort *geo.Point
		var clusterNode, externalNode *layoutgraph.Node
		for _, node := range cluster.Nodes {
			if err := guard.step(); err != nil {
				return nil, err
			}
			if edge.From == node {
				clusterPort = edge.SourcePort()
				clusterNode = node
				externalNode = edge.To
				break
			} else if edge.To == node {
				clusterPort = edge.TargetPort()
				clusterNode = node
				externalNode = edge.From
				break
			}
		}

		if clusterPort != nil {
			portToEdges[*clusterPort] = append(portToEdges[*clusterPort], clusterPortEdge{
				edge:         edge,
				clusterNode:  clusterNode,
				externalNode: externalNode,
			})
		}
	}

	return portToEdges, nil
}

// countUnrelatedRouteCrossingsGuarded counts crossings between candidatePoints
// and every other visible edge outside fanSet.
func countUnrelatedRouteCrossingsGuarded(
	g *layoutgraph.Graph,
	edge *layoutgraph.Edge,
	candidatePoints []*geo.Point,
	fanSet map[*layoutgraph.Edge]bool,
	guard *routeWorkGuard,
) (int64, error) {
	if len(candidatePoints) < 2 {
		return 0, nil
	}
	candidate := &layoutgraph.Edge{Points: candidatePoints}
	var count int64
	for _, other := range g.Edges {
		if err := guard.step(); err != nil {
			return 0, err
		}
		if other == nil || other == edge || other.IsInvisible || fanSet[other] || len(other.Points) < 2 {
			continue
		}
		for i := 0; i < len(candidatePoints)-1; i++ {
			p0, p1 := candidatePoints[i], candidatePoints[i+1]
			if p0 == nil || p1 == nil {
				continue
			}
			for j := 0; j < len(other.Points)-1; j++ {
				if err := guard.step(); err != nil {
					return 0, err
				}
				q0, q1 := other.Points[j], other.Points[j+1]
				if q0 == nil || q1 == nil {
					continue
				}
				if isNonSharedCrossing(candidate, other, i, j) {
					count++
				}
			}
		}
	}
	return count, nil
}

// findLineBorderIntersection finds where a line from nodeCenter towards targetPoint intersects the node's border
func findLineBorderIntersection(nodeCenter, targetPoint *geo.Point, node *layoutgraph.Node) *geo.Point {
	// Calculate direction vector
	dx := targetPoint.X - nodeCenter.X
	dy := targetPoint.Y - nodeCenter.Y

	if dx == 0 && dy == 0 {
		return nodeCenter
	}

	// Node boundaries
	left := node.TopLeft.X
	right := node.TopLeft.X + node.Width
	top := node.TopLeft.Y
	bottom := node.TopLeft.Y + node.Height

	var t float64 = math.Inf(1)

	// Check intersection with each edge of the rectangle
	if dx > 0 {
		// Right edge intersection
		t = math.Min(t, (right-nodeCenter.X)/dx)
	} else if dx < 0 {
		// Left edge intersection
		t = math.Min(t, (left-nodeCenter.X)/dx)
	}

	if dy > 0 {
		// Bottom edge intersection
		t = math.Min(t, (bottom-nodeCenter.Y)/dy)
	} else if dy < 0 {
		// Top edge intersection
		t = math.Min(t, (top-nodeCenter.Y)/dy)
	}

	if t == math.Inf(1) || t <= 0 {
		return nodeCenter
	}

	return &geo.Point{
		X: nodeCenter.X + t*dx,
		Y: nodeCenter.Y + t*dy,
	}
}

// straightLineIntersectsNonAncestorNodes checks if a straight line between two points
// intersects any nodes that are not ancestors of the edge's endpoints
func straightLineIntersectsNonAncestorNodesGuarded(g *layoutgraph.Graph, edge *layoutgraph.Edge, p1, p2 *geo.Point, guard *routeWorkGuard) (bool, error) {
	// Check intersection with all nodes in the graph
	for _, node := range g.Nodes {
		if err := guard.step(); err != nil {
			return false, err
		}
		// Skip invisible nodes and ancestors of either endpoint
		if node.IsInvisible {
			continue
		}
		fromDescendant, err := isDescendantOfWithRouteGuard(edge.From, node, guard)
		if err != nil {
			return false, err
		}
		toDescendant, err := isDescendantOfWithRouteGuard(edge.To, node, guard)
		if err != nil {
			return false, err
		}
		if fromDescendant || toDescendant {
			continue
		}

		// Skip if this node is one of the endpoints
		if node == edge.From || node == edge.To {
			continue
		}

		// Check if the straight line passes through this node
		if node.PassesThrough(p1, p2) {
			return true, nil
		}
	}

	return false, nil
}
