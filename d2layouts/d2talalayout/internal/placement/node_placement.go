package placement

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/grouping"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/invariant"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/lazyrand"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/loops"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/packing"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/proximity"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/trees"
	"github.com/d2lang/d2/lib/geo"
)

// placeNodes is phase 1 of the algorithm
func placeNodes(ctx context.Context, g *layoutgraph.Graph, root *layoutgraph.Node, randomSeed int64, prevEdgeAbductions []*layoutgraph.EdgeAbduction, ancestorObstacles []geo.Box) error {
	// Edge cases
	if len(g.Nodes) == 0 {
		return nil
	}

	if len(g.Nodes) == 1 {
		node := g.Nodes[0]
		if node.FixedTopLeft != nil {
			node.TopLeft = node.FixedTopLeft.Copy()
		} else {
			node.TopLeft = geo.NewPoint(0, 0)
		}
		g.SyncNestedGeometry()
		// there may be trees that need to be reconnected to this node
		if err := trees.Place(ctx, g, root); err != nil {
			return err
		}
		return direct(ctx, g, g.Nodes, root, directOptions{})
	}

	// This graph is one undergoing node placement in this call
	childrenGraph := layoutgraph.NewGraph()
	childrenGraph.CopyEntitiesFrom(g)

	// Add every direct child of the current root to the new graph
	for _, child := range g.Containers[root] {
		childrenGraph.AddNodeUnchecked(child)
	}
	if len(childrenGraph.Nodes) == 0 {
		return nil
	}

	// Project any obstacles from ancestor scopes into root's local interior
	// coordinate frame once (with a fresh slice, never mutating caller boxes).
	// Movable containers (root.FixedTopLeft == nil) have no fixed parent origin,
	// so parent-frame obstacles do not map to their local frame.
	localObstacles := projectAncestorObstacles(root, g.ContainerPadding(root, false), ancestorObstacles)

	edgeAbductions := g.AbductEdges(root, childrenGraph)
	abductionsRestored := false
	defer func() {
		if abductionsRestored {
			return
		}
		g.RestoreEdgeAbductions(edgeAbductions)
		layoutgraph.Nodes(g.Nodes).SetGraphReference(g)
	}()

	childrenOrder, err := PlaceChildrenOrder(ctx, g.Containers[root], edgeAbductions)
	if err != nil {
		return err
	}
	for _, child := range childrenOrder {
		if child.Hierarchy != nil {
			continue
		}
		// If the direct child is a container with more children, then recurse first
		// So we go from most nested to least (root)
		if child.IsContainer() {
			childObstacles := collectChildObstacles(g, root, child, localObstacles)
			if err := placeNodes(ctx, g, child, randomSeed, edgeAbductions, childObstacles); err != nil {
				return err
			}
			loops.UpdateOffsets(child)
			// descendant may have placed trees so we need to update containers map
			childrenGraph.Containers = g.Containers
		}
		if child.IsClusterVessel() {
			for _, n := range g.Clusters[child].Nodes {
				if n.IsContainer() {
					childObstacles := collectChildObstacles(g, root, n, localObstacles)
					if err := placeNodes(ctx, g, n, randomSeed, edgeAbductions, childObstacles); err != nil {
						return err
					}
					childrenGraph.Containers = g.Containers
				}
			}
		}
	}

	// we don't know how the subgraphs will be combined (unless it is only one),
	// but we can try to layout each subgraph assuming it is the only one and therefore it should try to avoid fixed ancestors
	// then when we combine subgraphs, we can also avoid fixed ancestors

	if err := proximity.AssignNears(ctx, childrenGraph, root, prevEdgeAbductions); err != nil {
		return err
	}
	if err := proximity.AssignHerds(ctx, childrenGraph, root, prevEdgeAbductions); err != nil {
		return err
	}
	applyInterfaceHints(ctx, childrenGraph, root)
	defer clearBoundaryWalls(childrenGraph.Nodes)
	// Each local search uses a single coordinate system. Cross-container and
	// cross-hierarchy hints are evaluated when the components are combined.
	restoreNears, err := layoutgraph.Nodes(childrenGraph.Nodes).DetachPlacementNears(ctx)
	if err != nil {
		return err
	}
	defer restoreNears()
	subgraphs, splitOwnership, err := childrenGraph.SplitSubgraphsTracked(ctx, layoutgraph.SplitOptions{
		IncludeNears:  true,
		TraverseTrees: true,
	}, nil)
	if err != nil {
		return err
	}
	splitCommitted := false
	defer func() {
		if !splitCommitted {
			// SplitSubgraphs redirects every reachable node to a temporary graph,
			// including Near-only nodes outside g.Nodes. Restore their exact prior
			// owners if any later placement work fails or panics.
			splitOwnership.Restore()
		}
	}()
	for _, subgraph := range subgraphs {
		subgraph.ComputeCellSize()
		layoutgraph.

			// Put all the nested nodes Graph reference as the subgraph
			// There are calls that use the node's graph reference
			Nodes(subgraph.Nodes).SetGraphReference(subgraph)

		// TODO: this must be a better check, like only select the nodes that must be placed
		// probably, we want to skip placing nodes that were already placed
		if subgraph.Nodes[0].Hierarchy == nil {
			// The lone member of an isolated component normally draws nothing.
			// Keep a direct generator in the annealing loop for larger components.
			var rng *rand.Rand
			if len(subgraph.Nodes) == 1 {
				rng = lazyrand.New(randomSeed)
			} else {
				rng = rand.New(rand.NewSource(randomSeed))
			}
			if err := placeNodesOrthogonally(ctx, root, subgraph, edgeAbductions, rng, localObstacles, randomSeed); err != nil {
				return err
			}
			for _, n := range subgraph.Nodes {
				if n.IsClusterVessel() {
					if _, err := optimizeCluster(ctx, subgraph.Clusters[n], true); err != nil {
						return err
					}
				}
			}
		}

		if err := trees.PlaceWithObstacles(ctx, subgraph, root, localObstacles); err != nil {
			return err
		}
		// Tree nodes and edges have been restored within subgraph but we need to also add these back to g
		for _, n := range subgraph.Nodes {
			for _, treeRoot := range g.Trees[n] {
				for _, tree := range append(trees.Descendants(treeRoot), treeRoot) {
					g.AddNodeUnchecked(tree.Node)
					g.AddEdge(tree.SentinelEdge)
				}
			}
		}

		// To determine within mirroring which container contents are reachable and should be recursively mirrored,
		// the edges need to be temporarily restored
		subgraph.RestoreEdgeAbductions(edgeAbductions)
		directErr := direct(ctx, subgraph, subgraph.Nodes, root, directOptions{edgeAbductions: edgeAbductions})
		subgraph.ApplyEdgeAbductions(edgeAbductions)
		if directErr != nil {
			return directErr
		}

		if err := validatePlacedNodes(root, subgraph.Nodes); err != nil {
			return err
		}
	}
	restoreNears()
	if err := orientSubgraphsAroundObstacles(ctx, g, root, subgraphs, localObstacles); err != nil {
		return err
	}
	if err := harmonizePeerSubgraphs(ctx, g, root, subgraphs, localObstacles); err != nil {
		return err
	}
	subgraphs = foldElongatedChainWithIsolated(g, root, subgraphs, localObstacles)
	combined, err := packing.CombineSubgraphsInContainer(ctx, g, root, subgraphs, localObstacles)
	if err != nil {
		return err
	}

	if err := orientSourceInterior(ctx, combined, root, localObstacles); err != nil {
		return err
	}
	if err := compactCylinderTableStar(ctx, combined, root, localObstacles); err != nil {
		return err
	}
	// Set the dimensions of the root according to outcome of node placement
	if root != nil {
		root.FitToGraph(combined, g.ContainerPadding(root, false))
		// The root may be a cluster node, in which case all the other cluster nodes have to also be resized
		for _, c := range g.Clusters {
			is := slices.Contains(c.Nodes, root)
			if is {
				c.Resize(c.Vessel)
			}
		}
	}

	g.RestoreEdgeAbductions(edgeAbductions)
	layoutgraph.Nodes(g.Nodes).SetGraphReference(g)
	abductionsRestored = true
	if err := orientContainerInteriorsHorizontally(ctx, g, root); err != nil {
		return err
	}
	splitCommitted = true

	return nil
}

// ancestorObstacleExtent is a finite extent used to represent semi-infinite
// forbidden half-planes / quadrants in a fixed container's local interior frame.
// It avoids Inf arithmetic while remaining far larger than any valid layout coordinate.
const ancestorObstacleExtent = 1e6

// projectAncestorObstacles transforms obstacles expressed in root's parent
// coordinate frame into root's local interior coordinate frame.
//
// Because root is pinned at FixedTopLeft = (rx, ry) and FitToGraph wraps its
// local children [0..W] x [0..H] with pad=(pL, pT, pR, pB), root's outer box
// spans [rx, rx+pL+W+pR] x [ry, ry+pT+H+pB]. That outer box overlaps obstacle
// o=[ox, ox+ow] x [oy, oy+oh] iff:
//   - rx < ox+ow and ry < oy+oh (otherwise root can never grow left/up into o), and
//   - W > ox - rx - pL - pR and H > oy - ry - pT - pB.
//
// Returning a fresh slice avoids in-place mutation of caller boxes, drops
// unreachable obstacles strictly left/above root, and composes associatively
// across nested fixed containers.
func projectAncestorObstacles(root *layoutgraph.Node, pad layoutgraph.Spacing, parentObstacles []geo.Box) []geo.Box {
	if root == nil || root.FixedTopLeft == nil || len(parentObstacles) == 0 {
		return nil
	}
	rx, ry := root.FixedTopLeft.X, root.FixedTopLeft.Y
	pL, pT, pR, pB := pad.Left(), pad.Top(), pad.Right(), pad.Bottom()
	out := make([]geo.Box, 0, len(parentObstacles))
	for _, o := range parentObstacles {
		if o.TopLeft == nil || o.Width <= 0 || o.Height <= 0 {
			continue
		}
		if o.TopLeft.X+o.Width <= rx || o.TopLeft.Y+o.Height <= ry {
			continue
		}
		var localX, localW float64
		if o.TopLeft.X <= rx {
			localX = -ancestorObstacleExtent
			localW = 2 * ancestorObstacleExtent
		} else {
			localX = o.TopLeft.X - rx - pL - pR
			localW = ancestorObstacleExtent
		}
		var localY, localH float64
		if o.TopLeft.Y <= ry {
			localY = -ancestorObstacleExtent
			localH = 2 * ancestorObstacleExtent
		} else {
			localY = o.TopLeft.Y - ry - pT - pB
			localH = ancestorObstacleExtent
		}
		out = append(out, geo.Box{
			TopLeft: geo.NewPoint(localX, localY),
			Width:   localW,
			Height:  localH,
		})
	}
	return out
}

// collectChildObstacles builds the obstacle list in root's local frame for a
// fixed child container right before recursing into it:
//   - returns nil when child is movable (no fixed origin in root's frame),
//   - merges root's already-projected localObstacles (propagating ancestor
//     constraints down to grandchildren), and
//   - adds every other fixed sibling n != child using n's live dimensions
//     (reflecting already-laid-out siblings and excluding child itself).
func collectChildObstacles(g *layoutgraph.Graph, root, child *layoutgraph.Node, localObstacles []geo.Box) []geo.Box {
	if child == nil || child.FixedTopLeft == nil {
		return nil
	}
	siblings := g.Containers[root]
	out := make([]geo.Box, 0, len(localObstacles)+len(siblings))
	out = append(out, localObstacles...)
	for _, n := range siblings {
		if n == child || n == nil || n.FixedTopLeft == nil {
			continue
		}
		w, h := fixedObstacleSize(g, n)
		out = append(out, geo.Box{
			TopLeft: n.FixedTopLeft.Copy(),
			Width:   w,
			Height:  h,
		})
	}
	return out
}

func fixedObstacleSize(g *layoutgraph.Graph, n *layoutgraph.Node) (float64, float64) {
	w, h := n.Width, n.Height
	if n.DesiredWidth != nil && *n.DesiredWidth > w {
		w = *n.DesiredWidth
	}
	if n.DesiredHeight != nil && *n.DesiredHeight > h {
		h = *n.DesiredHeight
	}
	if n.IsContainer() {
		pad := g.ContainerPadding(n, false)
		if minW := pad.Left() + pad.Right(); minW > w {
			w = minW
		}
		if minH := pad.Top() + pad.Bottom(); minH > h {
			h = minH
		}
	}
	if w <= 0 {
		w = 1
	}
	if h <= 0 {
		h = 1
	}
	return w, h
}

// skipIdlePasses lets placeNodesOrthogonally skip the passes of levels
// whose nodes the optimizers may not move (tests compare both ways).
var skipIdlePasses = true

// This routine is heavily based on the algorithm proposed in Graph Compact Orthogonal Layout Algorithm by Freivalds and Glagolevs
func placeNodesOrthogonally(ctx context.Context, root *layoutgraph.Node, subgraph *layoutgraph.Graph,
	edgeAbductions []*layoutgraph.EdgeAbduction, randGenerator *rand.Rand,
	obstacles []geo.Box, seed ...int64) error {
	fixed := subgraph.FixedNodes()
	memo := placementMemoFromContext(ctx)
	var memoKey string
	var memoEligible bool
	var memoTxGuard *limits.WorkGuard
	var memoSharedTxGuard bool
	var memoTxStart int64
	if memo != nil {
		if key, ok := buildPlacementMemoKey(root, subgraph, edgeAbductions, fixed, obstacles, seed); ok {
			memoKey = key
			memoEligible = true
			if g, shared, err := layoutgraph.ExistingTransactionWorkGuard(ctx, "PlaceNodes"); err == nil && shared {
				memoTxGuard = g
				memoSharedTxGuard = true
				memoTxStart = g.Used()
			}
			if entry, hit := memo.lookup(memoKey); hit {
				return applyPlacementMemoEntry(ctx, root, subgraph, edgeAbductions, fixed, obstacles, entry, memoTxGuard, memoSharedTxGuard)
			}
		}
	}
	initialized := false
	var err error
	if len(seed) > 0 && seed[0]%2 == 0 {
		initialized, err = initializeByGraphDistance(ctx, subgraph)
	}
	if err == nil && !initialized {
		err = initializeNodes(ctx, subgraph)
	}
	if err != nil {
		return err
	}
	// After nodes in this nesting level have been initialized, the inner cluster nodes and container children need to also move
	subgraph.SyncNestedGeometry()
	anchored := hasBoundaryWalls(subgraph)
	subgraph.WallBounds.Active = anchored
	if anchored {
		proximity.SyncHerdFences(subgraph)
	}

	numIterations := int(float64(nodePlacementIterations) * math.Sqrt(float64(len(subgraph.Nodes))))
	temp := 2 * math.Sqrt(float64(len(subgraph.Nodes)))
	coolingFactor := math.Pow(0.2/temp, 1.0/float64(numIterations))

	// run compaction every 9 iterations alternating between horizontal and vertical compaction
	compactionIteration := 9
	compactionAxis := horizontalAxis

	sizeless, err := newSizelessOptimizer(ctx, subgraph, randGenerator)
	if err != nil {
		return err
	}
	// In a level whose nodes the optimizers may not move (none has an edge
	// or a near inside its container, or each is fixed or in a tree; a
	// single node, typically) their passes change nothing: the sizeless
	// passes are skipped, and the sized optimizer runs its first pass only
	// (it still checks every node is placed). The compactions still run.
	// The skipped passes would only have charged their budgets and made
	// random draws that nothing after this level's passes uses.
	idle := sizeless.idle() && skipIdlePasses
	// The compactions every compactionIteration passes skip those known to
	// change nothing (compactionSchedule).
	var compactions compactionSchedule
	compactions.stats, _ = ctx.Value(scoreMemoContextKey{}).(*scoreMemoStats)
	defer compactions.release()
	for i := 0; i < numIterations/2; i++ {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("PlaceNodes: %w", err)
		}
		if !idle {
			if err := sizeless.optimize(ctx, temp); err != nil {
				return err
			}
		}

		if (i % compactionIteration) == 0 {
			if err := compactions.run(ctx, subgraph, compactionOptions{
				axis:   compactionAxis,
				factor: compactionFactor,
			}); err != nil {
				return err
			}
			compactionAxis = compactionAxis.opposite()
			sizeless.resetOccupied()
		}
		temp = temp * coolingFactor
	}

	if err := compaction(ctx, subgraph, compactionOptions{
		scratch:        &compactions.scratch,
		edgeAbductions: edgeAbductions,
		axis:           horizontalAxis,
		includeSizes:   true,
		factor:         compactionFactor,
		transition:     true,
	}); err != nil {
		return err
	}
	if err := compaction(ctx, subgraph, compactionOptions{
		scratch:        &compactions.scratch,
		edgeAbductions: edgeAbductions,
		axis:           verticalAxis,
		includeSizes:   true,
		factor:         compactionFactor,
		transition:     true,
	}); err != nil {
		return err
	}

	// if there are fixed nodes, we want to shift them to their fixed top left positions
	if len(fixed) > 0 {
		dx := fixed[0].FixedTopLeft.X - fixed[0].TopLeft.X
		dy := fixed[0].FixedTopLeft.Y - fixed[0].TopLeft.Y
		for _, n := range subgraph.Nodes {
			n.MoveWithChildren(dx, dy)
		}
		for _, n := range fixed {
			// adjust precisely ignoring cell size alignment
			n.MoveAbsWithChildren(n.FixedTopLeft.X, n.FixedTopLeft.Y)
		}
	}

	if err := validateCellSize(subgraph); err != nil {
		return err
	}
	for _, n := range subgraph.Nodes {
		if n.FixedTopLeft != nil {
			continue
		}

		x := n.TopLeft.X
		y := n.TopLeft.Y
		if math.Mod(n.TopLeft.X, subgraph.CellSize) != 0 {
			x = roundToPreviousCellSize(n.TopLeft.X, subgraph.CellSize)
		}
		if math.Mod(n.TopLeft.Y, subgraph.CellSize) != 0 {
			y = roundToPreviousCellSize(n.TopLeft.Y, subgraph.CellSize)
		}
		if x != n.TopLeft.X || y != n.TopLeft.Y {
			n.MoveAbsWithChildren(x, y)
		}
	}

	if err := validateGridAlignment(subgraph); err != nil {
		return err
	}

	// The turn cost is cached for edge length estimates, and we compute here
	subgraph.TurnCost()
	// Since the compaction factor is rather high, we estimate the overall maxLength would actually be ~half it
	subgraph.HalveTurnCost()

	sized, err := newSizedOptimizer(ctx, subgraph, root, edgeAbductions, randGenerator, obstacles)
	if err != nil {
		return err
	}
	defer sized.release()
	// A wall trial fixes its wall assignments for this level. Its scores
	// also read sibling positions and edges. The memo already invalidates on
	// every other mover, and begin/endExternalChanges cover compaction, cluster
	// changes and herd fences. Wall bounds only select additional candidates.
	sized.enableScoreMemo(ctx)

	proximity.SyncHerdFences(subgraph)
	// The sized phase anneals from the temperature the sizeless phase left
	// down to 0.2, compacting every compactionIteration passes with a factor
	// that falls to 1. A level whose phase would score more than
	// maxSizedPhaseWork edge terms (passes times twice its edges: each pass
	// scores every edge from both ends) runs only as many passes as fit. They
	// cool to the same final temperature, and each compaction among them takes
	// the factor of the matching point of the full schedule (vi below), so the
	// factor still falls to 1.
	firstSized := (numIterations / 2) + 1
	endSized := numIterations
	if edges := len(subgraph.Edges); edges > 0 && endSized-firstSized > maxSizedPhaseWork/(2*edges) {
		passes := max(1, maxSizedPhaseWork/(2*edges))
		endSized = firstSized + passes
		coolingFactor = math.Pow(0.2/temp, 1.0/float64(passes))
	}
	quietPasses := 0
	for i := firstSized; i < endSized; i++ {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("PlaceNodes: %w", err)
		}
		if idle {
			if i == firstSized {
				if _, err := sized.optimize(ctx, temp); err != nil {
					return err
				}
			}
		} else {
			changed, err := sized.optimize(ctx, temp)
			if err != nil {
				return err
			}
			// The annealing has settled when maxQuietSizedPasses passes in a
			// row moved, swapped and transposed nothing: the rest of the
			// phase (and its compactions) is skipped; the temp-0 passes below
			// still run.
			if changed {
				quietPasses = 0
			} else if quietPasses++; quietPasses >= maxQuietSizedPasses {
				break
			}
		}

		if (i % compactionIteration) == 0 {
			// These stages only move nodes and set herd fences: the
			// optimizer keeps its scores if they leave the graph as it was.
			sized.beginExternalChanges()
			vi := i
			if endSized < numIterations {
				vi = firstSized + (i-firstSized)*(numIterations-firstSized)/(endSized-firstSized)
			}
			factor := math.Max(1.0, 1.0+(2.0*float64(numIterations-vi-30)/(0.5*float64(numIterations))))
			if err := compactions.run(ctx, subgraph, compactionOptions{
				edgeAbductions: edgeAbductions,
				axis:           compactionAxis,
				includeSizes:   true,
				factor:         factor,
			}); err != nil {
				return err
			}
			compactionAxis = compactionAxis.opposite()

			if err := grouping.JoinDistancedClusters(ctx, subgraph); err != nil {
				return err
			}
			proximity.SyncHerdFences(subgraph)
			sized.endExternalChanges()
		}
		temp = temp * coolingFactor
	}
	sized.beginExternalChanges()
	if err := grouping.JoinDistancedClusters(ctx, subgraph); err != nil {
		return err
	}
	proximity.SyncHerdFences(subgraph)
	sized.endExternalChanges()

	for i := 0; i < 10 && !idle; i++ {
		changed, err := sized.optimize(ctx, 0.0)
		if err != nil {
			return err
		}
		if !changed {
			break
		}
	}
	if !idle {
		if anchored {
			if _, err := sized.lineUpHerds(ctx); err != nil {
				return err
			}
		}
	}
	var memoEntry *placementMemoEntry
	var memoProbe *HerdRowsProbe
	memoProbeClear := false
	if memoEligible {
		var txDelta int64
		if memoSharedTxGuard && memoTxGuard != nil {
			txDelta = memoTxGuard.Used() - memoTxStart
		}
		memoEntry = capturePlacementMemoEntry(subgraph, anchored, idle, txDelta)
		if !herdRows(ctx) {
			memoProbe, _ = ctx.Value(herdRowsProbeKey{}).(*HerdRowsProbe)
			if memoProbe != nil && !memoProbe.Staggered {
				memoProbeClear = true
			}
		}
	}
	if !idle {
		if err := sized.settleHerds(ctx); err != nil {
			return err
		}
	}
	if memoEntry != nil {
		if idle {
			memoEntry.staggeredKnown = true
			memoEntry.staggered = false
		} else if memoProbeClear {
			memoEntry.staggeredKnown = true
			memoEntry.staggered = memoProbe.Staggered
		}
		memo.store(memoKey, memoEntry)
	}

	if len(fixed) > 0 {
		dx := fixed[0].FixedTopLeft.X - fixed[0].TopLeft.X
		dy := fixed[0].FixedTopLeft.Y - fixed[0].TopLeft.Y
		for _, n := range subgraph.Nodes {
			n.MoveWithChildren(dx, dy)
		}
		for _, n := range fixed {
			// adjust precisely ignoring cell size alignment
			n.TopLeft = n.FixedTopLeft.Copy()
		}
	}
	return nil
}

func validatePlacedNodes(root *layoutgraph.Node, nodes []*layoutgraph.Node) error {
	for _, node := range nodes {
		if node.TopLeft == nil {
			return invariant.Errorf("node %d was not placed under container %d", node.ID, root.IDValue())
		}
	}
	return nil
}

func validateGridAlignment(g *layoutgraph.Graph) error {
	if err := validateCellSize(g); err != nil {
		return err
	}
	for _, node := range g.Nodes {
		if node.FixedTopLeft != nil {
			continue
		}
		if node.TopLeft == nil {
			return invariant.Errorf("node %d has no position", node.ID)
		}
		if math.Mod(node.TopLeft.X, g.CellSize) != 0 || math.Mod(node.TopLeft.Y, g.CellSize) != 0 {
			return invariant.Errorf(
				"node %d at (%v, %v) is not aligned to cell size %v",
				node.ID,
				node.TopLeft.X,
				node.TopLeft.Y,
				g.CellSize,
			)
		}
	}
	return nil
}

func validateCellSize(g *layoutgraph.Graph) error {
	if g.CellSize < 1 || math.IsNaN(g.CellSize) || math.IsInf(g.CellSize, 0) || math.Trunc(g.CellSize) != g.CellSize {
		return invariant.Errorf("invalid cell size %v", g.CellSize)
	}
	return nil
}
func PlaceChildrenOrder(ctx context.Context, nodes []*layoutgraph.Node, edgeAbductions []*layoutgraph.EdgeAbduction) ([]*layoutgraph.Node, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("PlaceChildrenOrder: %w", err)
	}
	expected := make(map[*layoutgraph.Node]struct{}, len(nodes))
	connected := make(map[*layoutgraph.Node]map[*layoutgraph.Node]struct{}, len(nodes))
	for _, node := range nodes {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("PlaceChildrenOrder: %w", err)
		}
		if node == nil {
			return nil, invariant.New("container has a nil child")
		}
		if _, duplicate := expected[node]; duplicate {
			return nil, invariant.Errorf("container has duplicate child %s", node.DebugID())
		}
		expected[node] = struct{}{}
		connected[node] = make(map[*layoutgraph.Node]struct{})
	}
	for _, edgeAbduction := range edgeAbductions {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("PlaceChildrenOrder: %w", err)
		}
		if edgeAbduction == nil {
			return nil, invariant.New("child ordering has a nil edge abduction")
		}
		from := edgeAbduction.CurrentFrom
		to := edgeAbduction.CurrentTo
		if _, ok := expected[from]; ok {
			if _, adjacent := expected[to]; adjacent {
				connected[from][to] = struct{}{}
			}
		}
		if _, ok := expected[to]; ok {
			if _, adjacent := expected[from]; adjacent {
				connected[to][from] = struct{}{}
			}
		}
	}

	ordered := make([]*layoutgraph.Node, 0, len(nodes))
	orderedSet := make(map[*layoutgraph.Node]struct{}, len(nodes))
	appendNode := func(node *layoutgraph.Node) {
		ordered = append(ordered, node)
		orderedSet[node] = struct{}{}
		delete(connected, node)
	}
	for _, node := range nodes {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("PlaceChildrenOrder: %w", err)
		}
		if len(connected[node]) == 0 {
			appendNode(node)
		}
	}

	for len(ordered) < len(nodes) {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("PlaceChildrenOrder: %w", err)
		}
		leastDegree := len(nodes) + 1
		var start *layoutgraph.Node
		for _, node := range nodes {
			adjacent, pending := connected[node]
			if pending && len(adjacent) < leastDegree {
				leastDegree = len(adjacent)
				start = node
			}
		}
		if start == nil {
			return nil, invariant.New("could not order all container children")
		}

		visited := make(map[*layoutgraph.Node]struct{})
		queue := []*layoutgraph.Node{start}
		for len(queue) > 0 {
			if err := ctx.Err(); err != nil {
				return nil, fmt.Errorf("PlaceChildrenOrder: %w", err)
			}
			current := queue[0]
			queue = queue[1:]
			if _, seen := visited[current]; seen {
				continue
			}
			visited[current] = struct{}{}
			if _, alreadyOrdered := orderedSet[current]; alreadyOrdered {
				continue
			}
			appendNode(current)
			for _, edgeAbduction := range edgeAbductions {
				var adjacent *layoutgraph.Node
				if edgeAbduction.CurrentFrom == current {
					adjacent = edgeAbduction.CurrentTo
				} else if edgeAbduction.CurrentTo == current {
					adjacent = edgeAbduction.CurrentFrom
				}
				if _, ok := expected[adjacent]; ok {
					queue = append(queue, adjacent)
				}
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("PlaceChildrenOrder: %w", err)
	}
	return ordered, nil
}

// syncHerdFences sets the Val of the herd to the bounds of the graph
// .   ┌─────┐
// .   │     │
// .   │     │
// .   │     │
// .   └─────┘
