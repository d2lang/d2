package placement

import (
	"context"
	"fmt"
	"math"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/invariant"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placementcost"

	"github.com/d2lang/d2/lib/geo"
)

// compaction serves two functions:
// 1. Inflate nodes to create room for more optimal node placements (escaping local maximums)
// 2. Reduce distance between nodes too far apart
//
// We use compaction to inflate when transitioning from sizeless phase to sized phase, which the transition flag is for
type compactionOptions struct {
	scratch        *compactionScratch
	edgeAbductions []*layoutgraph.EdgeAbduction
	axis           layoutAxis
	includeSizes   bool
	factor         float64
	transition     bool
	moveWorkLimit  uint64
}

type compactionScratch struct {
	// A schedule owns this scratch for one placement level. The optimizers
	// change geometry and herd fences, but restore any temporarily suppressed
	// edges before returning to compaction. Validation only inspects topology,
	// slice capacities and routes. None of those change between passes.
	validated    *layoutgraph.Graph
	level, trial positionScratch
}

func compaction(ctx context.Context, g *layoutgraph.Graph, options compactionOptions) (err error) {
	if !options.axis.valid() {
		return fmt.Errorf("TALA Compaction requires an axis")
	}
	if options.factor <= 0 || math.IsNaN(options.factor) || math.IsInf(options.factor, 0) {
		return fmt.Errorf("TALA Compaction requires a finite positive factor")
	}
	edgeAbductions := options.edgeAbductions
	isHorizontal := options.axis.isHorizontal()
	includeSizes := options.includeSizes
	factor := options.factor
	transition := options.transition
	scratch := options.scratch
	if scratch == nil {
		scratch = new(compactionScratch)
	}
	// Keep the full walk for standalone calls and for contexts that can
	// observe the individual cancellation polls.
	if g == nil || scratch.validated != g || ctx == nil || ctx.Done() == nil {
		if err := layoutgraph.Validate(ctx, "Compaction", g); err != nil {
			return err
		}
		scratch.validated = g
	} else if err := ctx.Err(); err != nil {
		return fmt.Errorf("Compaction: %w", err)
	}
	originalCosts := g.RoutingCosts()
	originalPositions, err := scratch.level.snapshotNodePositionsContext(ctx, "Compaction", g.Nodes)
	if err != nil {
		return err
	}
	complete := false
	defer func() {
		if !complete {
			restoreNodePositions(originalPositions)
			g.RestoreRoutingCosts(originalCosts)
		}
	}()

	visibilityEdges, err := visibilityEdges(ctx, g, isHorizontal, includeSizes)
	if err != nil {
		return err
	}

	inflateAlongAxis(g, isHorizontal, includeSizes, factor, visibilityEdges, transition)
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("Compaction: %w", err)
	}

	// We're returning early during transition because the below calls assume no overlap
	// And during transition, there can be temporary overlaps along a dimension
	// The main point of the transition is just to inflate anyway, there shouldn't be any compacting needed because
	// they inflate to the minimum possible value
	if transition {
		complete = true
		return nil
	}

	for i := 0; i < 20; i++ {
		changed, err := scratch.trial.shiftSubgraphs(ctx, g, isHorizontal, includeSizes, factor, edgeAbductions, visibilityEdges)
		if err != nil {
			return err
		}
		if !changed {
			break
		}
	}
	moveWorkLimit := options.moveWorkLimit
	if moveWorkLimit == 0 || moveWorkLimit > limits.MaxOptimizationWorkUnits {
		moveWorkLimit = limits.MaxOptimizationWorkUnits
	}
	movesGuard, err := limits.NewOptimizationWorkGuard(ctx, "CompactionMoves", moveWorkLimit)
	if err != nil {
		return err
	}

	for i := 0; i < 20; i++ {
		changed, err := compactAlongAxis(ctx, g, isHorizontal, includeSizes, factor, edgeAbductions, visibilityEdges, movesGuard)
		if err != nil {
			return err
		}
		if !changed {
			break
		}
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("Compaction: %w", err)
	}
	complete = true
	return nil
}

func orderedAlongAxis(g *layoutgraph.Graph, isHorizontal bool) []*layoutgraph.Node {
	orderedNodes := make([]*layoutgraph.Node, len(g.Nodes))
	copy(orderedNodes, g.Nodes)

	sortSliceExact(orderedNodes, func(a, b *layoutgraph.Node) bool {
		return alongAxisLess(a, b, isHorizontal)
	})
	return orderedNodes
}

// alongAxisLess orders nodes by their top-left coordinate on the axis, then
// by ID.
func alongAxisLess(a, b *layoutgraph.Node, isHorizontal bool) bool {
	if isHorizontal {
		if a.TopLeft.X == b.TopLeft.X {
			return a.ID < b.ID
		}
		return a.TopLeft.X < b.TopLeft.X
	}
	if a.TopLeft.Y == b.TopLeft.Y {
		return a.ID < b.ID
	}
	return a.TopLeft.Y < b.TopLeft.Y
}

// shiftSubgraphs tries to move entire subgraphs of the visibility graph, for a more global attempt to close gaps
// The primary purpose is to escape local maximas, like in this case below, where no individual nodes would move closer to each other
// .        ┌───┐  ┌───┐
// .   ┌────►   ├──►   │
// .   │    └───┘  └───┘
// . ┌─┴─┐
// . │   │
// . └─▲─┘
// .   │
// . ┌─┴─┐
// . │   │
// . └───┘
func shiftSubgraphs(ctx context.Context, g *layoutgraph.Graph, isHorizontal, includeSizes bool, factor float64, edgeAbductions []*layoutgraph.EdgeAbduction, vEdges layoutgraph.Edges) (bool, error) {
	return new(positionScratch).shiftSubgraphs(ctx, g, isHorizontal, includeSizes, factor, edgeAbductions, vEdges)
}

func (scratch *positionScratch) shiftSubgraphs(ctx context.Context, g *layoutgraph.Graph, isHorizontal, includeSizes bool, factor float64, edgeAbductions []*layoutgraph.EdgeAbduction, vEdges layoutgraph.Edges) (bool, error) {
	changed := false
	subgraphSet := make(map[*layoutgraph.Node][]*layoutgraph.Node)
	orderedSubgraphRoots := []*layoutgraph.Node{}

	orderedNodes := orderedAlongAxis(g, isHorizontal)

	for _, node := range orderedNodes {
		nearestFrom := nearestFrom(vEdges, node, isHorizontal, includeSizes)
		if nearestFrom == nil {
			subgraphSet[node] = []*layoutgraph.Node{node}
			orderedSubgraphRoots = append(orderedSubgraphRoots, node)
		} else {
			subgraphSet[nearestFrom] = append(subgraphSet[nearestFrom], node)
		}
	}

	filtered := []*layoutgraph.Node{}
	for _, root := range orderedSubgraphRoots {
		sgHasFixedNode := false
		for _, n := range subgraphSet[root] {
			if n.FixedTopLeft != nil {
				sgHasFixedNode = true
				break
			}
		}
		if sgHasFixedNode {
			delete(subgraphSet, root)
		} else {
			filtered = append(filtered, root)
		}
	}
	orderedSubgraphRoots = filtered
	fixedNodes := g.FixedNodes()

	sortSliceExact(orderedSubgraphRoots, func(a, b *layoutgraph.Node) bool {
		return alongAxisLess(a, b, isHorizontal)
	})

	globallyFurthestBehind := globallyFurthestBehind(g, isHorizontal)
	// One buffer serves every root's non-subgraph list (rebuilt per root
	// with the same contents and order).
	nonSubgraphBuffer := make([]*layoutgraph.Node, 0, len(fixedNodes)+len(g.Nodes))
	var candidates compactionCandidateBuffer
	for _, furthestBehind := range orderedSubgraphRoots {
		subgraph := subgraphSet[furthestBehind]
		floorDecrease := 0
		if isHorizontal && furthestBehind.TopLeft.X == globallyFurthestBehind.TopLeft.X ||
			!isHorizontal && furthestBehind.TopLeft.Y == globallyFurthestBehind.TopLeft.Y {
			floorDecrease = 2
		}
		possibleMoves, err := candidates.moves(ctx, g, furthestBehind, factor, isHorizontal, includeSizes, floorDecrease, vEdges)
		if err != nil {
			return false, err
		}
		possibleMoves = append(possibleMoves, furthestBehind.TopLeft.Copy())

		// shifting subgraphs shouldn't introduce any overlaps between subgraph nodes, but we still need to check for overlaps with nodes not in this subgraph
		nonSubgraphNodes := append(nonSubgraphBuffer[:0], fixedNodes...)
		for _, otherN := range g.Nodes {
			in := slices.Contains(subgraph, otherN)
			if !in {
				nonSubgraphNodes = append(nonSubgraphNodes, otherN)
			}
		}

		symmetryCost := 1.0
		if includeSizes {
			symmetryCost = g.CellSize
		}
		symmetryCost *= float64(layoutgraph.Nodes(subgraph).NumAdjacent())

		bestEdgeDistance, err := placementcost.NodesEdgeLength(ctx, layoutgraph.Nodes(subgraph), placementcost.EdgeLengthOptions{EdgeAbductions: edgeAbductions, IncludeNodeSizes: includeSizes, EnforceMinimumGap: false, PenalizeDirection: true})
		if err != nil {
			return false, err
		}
		baseEdgeDistance := bestEdgeDistance
		bestDelta := 0.0

		originalPositions, err := scratch.snapshotNodePositionsContext(ctx, "Compaction", subgraph)
		if err != nil {
			return false, err
		}
		// A zero-delta move moves nothing, so when every earlier move was
		// undone exactly, it scores the geometry the base distance was
		// computed for. restoreNodePositions writes the snapshot values back
		// in place; it undoes a move exactly when the snapshot holds every
		// node MoveWithChildren moves.
		zeroDeltaIsBase := snapshotCoversSubgraphMoves(originalPositions, subgraph)
		// Moves end with the current position, usually also the last generated
		// move. A zero delta moves nothing (MoveWithChildren returns at once),
		// so two consecutive zero-delta evaluations see the same state and give
		// the same cost; the second reuses the first's.
		previousZero, previousZeroDistance := false, 0.0
		for _, move := range possibleMoves {
			var delta float64
			if isHorizontal {
				delta = furthestBehind.TopLeft.X - move.X
			} else {
				delta = furthestBehind.TopLeft.Y - move.Y
			}
			if delta == 0 && previousZero {
				if previousZeroDistance < bestEdgeDistance {
					bestEdgeDistance = previousZeroDistance
					bestDelta = delta
				}
				continue
			}
			previousZero = false

			overlaps := false
			for _, n := range subgraph {
				p := n.TopLeft.Copy()
				if isHorizontal {
					p.X -= delta
				} else {
					p.Y -= delta
				}
				if len(fixedNodes) > 0 {
					if n.PointPastFixedOrigin(p.X, p.Y, includeSizes) {
						overlaps = true
						break
					}
				}
				for _, otherN := range nonSubgraphNodes {
					if includeSizes {
						if n.DoesOverlapAt(otherN, p) {
							overlaps = true
							break
						}
					} else {
						if nonNilEquals(otherN.TopLeft, p) {
							overlaps = true
							break
						}
					}
				}
				if overlaps {
					break
				}
			}
			if overlaps {
				continue
			}

			for _, node := range subgraph {
				if isHorizontal {
					node.MoveWithChildren(-delta, 0)
				} else {
					node.MoveWithChildren(0, -delta)
				}
			}

			var edgeDistanceAfter float64
			if delta == 0 && zeroDeltaIsBase {
				edgeDistanceAfter = baseEdgeDistance
			} else {
				edgeDistanceAfter, err = placementcost.NodesEdgeLength(ctx, layoutgraph.Nodes(subgraph), placementcost.EdgeLengthOptions{EdgeAbductions: edgeAbductions, IncludeNodeSizes: includeSizes, EnforceMinimumGap: false, PenalizeDirection: true})
				if err != nil {
					restoreNodePositions(originalPositions)
					return false, err
				}
			}
			if includeSizes {
				symmetry, err := placementcost.NodesSymmetry(ctx, layoutgraph.Nodes(subgraph), edgeAbductions)
				if err != nil {
					restoreNodePositions(originalPositions)
					return false, err
				}
				edgeDistanceAfter -= symmetry * symmetryCost
			}

			restoreNodePositions(originalPositions)

			if delta == 0 {
				previousZero, previousZeroDistance = true, edgeDistanceAfter
			}
			if edgeDistanceAfter < bestEdgeDistance {
				bestEdgeDistance = edgeDistanceAfter
				bestDelta = delta
			}
		}
		if bestDelta != 0 {
			changed = true
			for _, node := range subgraph {
				if isHorizontal {
					node.MoveWithChildren(-bestDelta, 0)
				} else {
					node.MoveWithChildren(0, -bestDelta)
				}
			}
		}
	}
	return changed, nil
}

// snapshotCoversSubgraphMoves reports whether snapshots hold every node that
// MoveWithChildren moves for a node of subgraph: the node itself and its
// graph's AllDescendantNodes(node, true).
func snapshotCoversSubgraphMoves(snapshots []nodePositionSnapshot, subgraph []*layoutgraph.Node) bool {
	holds := snapshotHolds(snapshots)
	for _, node := range subgraph {
		if !holds(node) || node.Graph == nil {
			return false
		}
		for _, descendant := range node.Graph.AllDescendantNodes(node, true) {
			if !holds(descendant) {
				return false
			}
		}
	}
	return true
}

// snapshotHolds returns a membership test for the snapshotted nodes: a scan
// for short lists, a set otherwise.
func snapshotHolds(snapshots []nodePositionSnapshot) func(*layoutgraph.Node) bool {
	if len(snapshots) <= smallNodeSetScan {
		return func(node *layoutgraph.Node) bool {
			for i := range snapshots {
				if snapshots[i].node == node {
					return true
				}
			}
			return false
		}
	}
	held := make(map[*layoutgraph.Node]struct{}, len(snapshots))
	for _, snapshot := range snapshots {
		held[snapshot.node] = struct{}{}
	}
	return func(node *layoutgraph.Node) bool {
		_, ok := held[node]
		return ok
	}
}

// inflateAlongAxis makes sure that the appropriate amount of distance (based on factor) between connected (in vGraph) nodes
func inflateAlongAxis(g *layoutgraph.Graph, isHorizontal, includeSizes bool, factor float64, vEdges layoutgraph.Edges, transition bool) {
	orderedNodes := orderedAlongAxis(g, isHorizontal)
	hasFixedNode := g.HasFixedNode()

	for _, node := range orderedNodes {
		nearestFrom := nearestFrom(vEdges, node, isHorizontal, includeSizes)
		if nearestFrom == nil {
			// TODO reconsider this
			if hasFixedNode && transition && node.FixedTopLeft == nil {
				// during transition we want all nodes to move to a cellSize even if they don't have a nearestFrom
				if isHorizontal {
					node.MoveAbsWithChildren(roundToPreviousCellSize(node.TopLeft.X, g.CellSize), node.TopLeft.Y)
				} else {
					node.MoveAbsWithChildren(node.TopLeft.X, roundToPreviousCellSize(node.TopLeft.Y, g.CellSize))
				}
			}
			continue
		}
		// we don't want to move fixed nodes but we transitioning from sizeless to sized is an exception
		if node.FixedTopLeft != nil && !transition {
			continue
		}

		// Edge case:
		// During transition, because there are temporary overlaps, we want to maintain those overlaps for visibility edges in
		// the subsequent iteration of compaction. If one is connected and another is not, then that overlap can be lost.
		// So we force it to be maintained.
		var delta int
		if transition {
			delta = layoutgraph.ConnectedNodeGap
		} else {
			delta = node.DeltaTo(nearestFrom, node.TopLeft)
		}
		floor := compactionFloor(g, nearestFrom, factor, isHorizontal, includeSizes, delta)
		if isHorizontal {
			if includeSizes {
				if floor*g.CellSize > node.TopLeft.X {
					node.MoveAbsWithChildren(floor*g.CellSize, node.TopLeft.Y)
				}
			} else {
				if floor > node.TopLeft.X {
					node.MoveAbsWithChildren(floor, node.TopLeft.Y)
				}
			}
		} else {
			if includeSizes {
				if floor*g.CellSize > node.TopLeft.Y {
					node.MoveAbsWithChildren(node.TopLeft.X, floor*g.CellSize)
				}
			} else {
				if floor > node.TopLeft.Y {
					node.MoveAbsWithChildren(node.TopLeft.X, floor)
				}
			}
		}
	}
}

// Each node moves as far back as possible while making progress towards an adjacent node
// (this is a visibility edge)
// Before
// ┌───┐                       ┌───┐
// │ A ├──────────────────────►│B  │
// └───┘                       └───┘
// After
// ┌───┐     ┌───┐
// │ A ├────►│B  │
// └───┘     └───┘
//
// E.g. if it's moving away from all nodes, then it shouldn't keep moving back, even if there's a gap between it and the nearest behind
func compactAlongAxis(ctx context.Context, g *layoutgraph.Graph, isHorizontal, includeSizes bool, factor float64, edgeAbductions []*layoutgraph.EdgeAbduction, vEdges layoutgraph.Edges, guard *limits.OptimizationWorkGuard) (bool, error) {
	changed := false

	orderedNodes := orderedAlongAxis(g, isHorizontal)
	var candidates compactionCandidateBuffer

	for _, node := range orderedNodes {
		if node.FixedTopLeft != nil {
			continue
		}
		possibleMoves, err := candidates.moves(ctx, g, node, factor, isHorizontal, includeSizes, 0, vEdges)
		if err != nil {
			return false, err
		}
		possibleMoves = append(possibleMoves, node.TopLeft.Copy())

		moved, err := moveNodeToBest(ctx, g, node, possibleMoves, edgeAbductions, includeSizes, guard)
		if err != nil {
			return false, err
		}
		if moved {
			changed = true
		}
	}

	return changed, nil
}

func visibilityEdges(ctx context.Context, g *layoutgraph.Graph, isHorizontal, includeSizes bool) (layoutgraph.Edges, error) {
	guard, err := limits.NewWorkGuard(ctx, "CompactionVisibility", limits.MaxEngineWorkUnits)
	if err != nil {
		return nil, err
	}
	edges := []*layoutgraph.Edge{}
	for _, node := range g.Nodes {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		for _, otherNode := range g.Nodes {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			if node.ID == otherNode.ID {
				continue
			}

			delta := float64(node.DeltaTo(otherNode, node.TopLeft))
			if !node.VisibilityGraphCandidate(isHorizontal, true, includeSizes, otherNode, delta) {
				continue
			}

			blocked, err := isVisibilityGraphEdgeBlocked(g, isHorizontal, includeSizes, node, otherNode, guard)
			if err != nil {
				return nil, err
			}
			if !blocked {
				edges = append(edges, layoutgraph.NewEdge(node, otherNode))
			}
		}
	}

	if err := guard.Finish(); err != nil {
		return nil, err
	}
	return edges, nil
}

func isVisibilityGraphEdgeBlocked(g *layoutgraph.Graph,
	isHorizontal, includeSizes bool,
	nodeA, nodeB *layoutgraph.Node,
	guard *limits.WorkGuard,
) (bool, error) {
	for _, node := range g.Nodes {
		if err := guard.Step(); err != nil {
			return false, err
		}
		if (node.ID == nodeA.ID) || (node.ID == nodeB.ID) {
			continue
		}

		if node.IsBlocked(nodeA, nodeB, includeSizes, isHorizontal) {
			return true, nil
		}
	}

	return false, nil
}

func nearestFrom(edges layoutgraph.Edges, node *layoutgraph.Node, isHorizontal, includeSizes bool) *layoutgraph.Node {
	var nearestBehind *layoutgraph.Node

	largestBehindDistance := math.Inf(-1)

	for _, edge := range edges {
		if edge.To == node {
			if isHorizontal {
				if includeSizes {
					if edge.From.TopLeft.X+edge.From.Width > largestBehindDistance {
						largestBehindDistance = edge.From.TopLeft.X + edge.From.Width
						nearestBehind = edge.From
					}
				} else {
					if edge.From.TopLeft.X > largestBehindDistance {
						largestBehindDistance = edge.From.TopLeft.X
						nearestBehind = edge.From
					}
				}
			} else {
				if includeSizes {
					if edge.From.TopLeft.Y+edge.From.Height > largestBehindDistance {
						largestBehindDistance = edge.From.TopLeft.Y + edge.From.Height
						nearestBehind = edge.From
					}
				} else {
					if edge.From.TopLeft.Y > largestBehindDistance {
						largestBehindDistance = edge.From.TopLeft.Y
						nearestBehind = edge.From
					}
				}
			}
		}
	}

	return nearestBehind
}

// compactionFloor returns the floor value along an axis that a node must satisfy, given the anchor.
// if include sizes, it returns it as a number of cell size
func compactionFloor(g *layoutgraph.Graph, anchor *layoutgraph.Node, factor float64, isHorizontal, includeSizes bool, padding int) float64 {
	var floor float64

	if isHorizontal {
		if includeSizes {
			floor = math.Ceil((anchor.TopLeft.X + (factor * anchor.Width)) / g.CellSize)
		} else {
			floor = anchor.TopLeft.X + math.Floor(factor)
		}
	} else {
		if includeSizes {
			floor = math.Ceil((anchor.TopLeft.Y + (factor * anchor.Height)) / g.CellSize)
		} else {
			floor = anchor.TopLeft.Y + math.Floor(factor)
		}
	}

	if includeSizes {
		var anchorVal float64
		if isHorizontal {
			anchorVal = anchor.TopLeft.X + anchor.Width
		} else {
			anchorVal = anchor.TopLeft.Y + anchor.Height
		}
		for (floor*g.CellSize - anchorVal) <= float64(padding) {
			floor += 1
		}
	}

	return floor
}

func globallyFurthestBehind(g *layoutgraph.Graph, isHorizontal bool) *layoutgraph.Node {
	globallyFurthestBehind := g.Nodes[0]
	for _, n := range g.Nodes {
		if isHorizontal {
			if n.TopLeft.X < globallyFurthestBehind.TopLeft.X {
				globallyFurthestBehind = n
			}
		} else {
			if n.TopLeft.Y < globallyFurthestBehind.TopLeft.Y {
				globallyFurthestBehind = n
			}
		}
	}
	return globallyFurthestBehind
}

type compactionCandidateBuffer struct {
	points    []geo.Point
	positions []*geo.Point
}

// moves returns positions between the nearest node behind and the current node.
// floorDecrease widens the range for a globally furthest-behind node.
// The points are read only for one candidate search. Reuse the backing
// arrays across consecutive node searches in the same compaction pass.
func (buffer *compactionCandidateBuffer) moves(ctx context.Context, g *layoutgraph.Graph, node *layoutgraph.Node, factor float64, isHorizontal, includeSizes bool, floorDecrease int, vEdges layoutgraph.Edges) ([]*geo.Point, error) {
	var guard limits.WorkGuard
	if err := guard.Init(ctx, "CompactionCandidates", limits.MaxEngineWorkUnits); err != nil {
		return nil, err
	}
	nearestBehind := nearestFrom(vEdges, node, isHorizontal, includeSizes)

	// Node is at the start of visibility graph chain
	if nearestBehind == nil {
		nearestBehind = globallyFurthestBehind(g, isHorizontal)
	}

	floor := compactionFloor(g, nearestBehind, factor, isHorizontal, includeSizes, node.DeltaTo(nearestBehind, node.TopLeft))

	hasFixed := g.HasFixedNode()

	if isHorizontal {
		// If it's same node or a node on another axis, no need add size buffer
		var nearestBehindAnotherAxis bool
		if includeSizes {
			nearestBehindAnotherAxis = (nearestBehind.TopLeft.Y > node.TopLeft.Y+node.Height) ||
				(nearestBehind.TopLeft.Y+nearestBehind.Height < node.TopLeft.Y)
		} else {
			nearestBehindAnotherAxis = nearestBehind.TopLeft.Y != node.TopLeft.Y
		}
		if (nearestBehind.TopLeft.X == node.TopLeft.X) || nearestBehindAnotherAxis {
			if includeSizes {
				floor = nearestBehind.TopLeft.X / g.CellSize
				// with fixed positions floor may not be exactly on a cellSize
				if hasFixed {
					floor = math.Round(floor)
				}
			} else {
				floor = nearestBehind.TopLeft.X
			}
		}
	} else {
		var nearestBehindAnotherAxis bool
		if includeSizes {
			nearestBehindAnotherAxis = (nearestBehind.TopLeft.X > node.TopLeft.X+node.Width) ||
				(nearestBehind.TopLeft.X+nearestBehind.Width < node.TopLeft.X)
		} else {
			nearestBehindAnotherAxis = nearestBehind.TopLeft.X != node.TopLeft.X
		}
		if (nearestBehind.TopLeft.Y == node.TopLeft.Y) || nearestBehindAnotherAxis {
			if includeSizes {
				floor = nearestBehind.TopLeft.Y / g.CellSize
				// with fixed positions floor may not be exactly on a cellSize
				if hasFixed {
					floor = math.Round(floor)
				}
			} else {
				floor = nearestBehind.TopLeft.Y
			}
		}
	}

	// Every node needs to include at least itself
	var ceil float64
	if isHorizontal {
		if includeSizes {
			ceil = node.TopLeft.X / g.CellSize
		} else {
			ceil = node.TopLeft.X
		}
	} else {
		if includeSizes {
			ceil = node.TopLeft.Y / g.CellSize
		} else {
			ceil = node.TopLeft.Y
		}
	}
	start := floor - float64(floorDecrease)
	if math.IsNaN(start) || math.IsInf(start, 0) || math.IsNaN(ceil) || math.IsInf(ceil, 0) {
		return nil, invariant.New("compaction candidate range is not finite")
	}
	candidateCount := 0
	if start <= ceil {
		count := math.Floor(ceil-start) + 1
		if count > maxCompactionCandidateCount {
			return nil, fmt.Errorf(
				"TALA compaction candidate count %.0f exceeds limit %d",
				count,
				maxCompactionCandidateCount,
			)
		}
		candidateCount = int(count)
	}
	// The caller appends the current position after the generated candidates.
	buffer.positions = slices.Grow(buffer.positions[:0], candidateCount+1)
	buffer.points = slices.Grow(buffer.points[:0], candidateCount)
	positions, points := buffer.positions, buffer.points
	for i := start; i <= ceil; i++ {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		var p geo.Point
		if isHorizontal {
			if includeSizes {
				p = geo.Point{X: i * g.CellSize, Y: node.TopLeft.Y}
			} else {
				p = geo.Point{X: i, Y: node.TopLeft.Y}
			}
		} else {
			if includeSizes {
				p = geo.Point{X: node.TopLeft.X, Y: i * g.CellSize}
			} else {
				p = geo.Point{X: node.TopLeft.X, Y: i}
			}
		}

		points = append(points, p)
		positions = append(positions, &points[len(points)-1])
	}
	if err := guard.Finish(); err != nil {
		return nil, err
	}
	return positions, nil
}
