package placement

import (
	"context"
	"math"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placementcost"
	"github.com/d2lang/d2/lib/geo"
)

// C is the current node:
//
/*
// X
// |
// E -- A
// |    |
// D    C
//	    |
//	    B
//
// # We can tranpose C-B around A to get
//
// X
// |
// E -- A -- C -- B
// |
// D
//
// Which is more symmetrical
*/
func transpose(ctx context.Context, g *layoutgraph.Graph, node *layoutgraph.Node, edgeAbductions []*layoutgraph.EdgeAbduction) (bool, error) {
	return transposeWithBranch(ctx, g, node, edgeAbductions, nil)
}

func transposeWithBranch(ctx context.Context, g *layoutgraph.Graph, node *layoutgraph.Node, edgeAbductions []*layoutgraph.EdgeAbduction, branch *transposeBranch) (bool, error) {
	ctx, _, err := layoutgraph.EnsureTransactionWorkGuard(ctx, "TransposeTransactions")
	if err != nil {
		return false, err
	}
	if node.Hierarchy != nil {
		return false, nil
	}
	if _, has := g.NodeToTree[node]; has {
		return false, nil
	}
	if g.IsTreeSentinel(node) {
		return false, nil
	}
	if node.FixedTopLeft != nil {
		return false, nil
	}
	// Maybe re-enable when I see a use case
	for _, e := range edgeAbductions {
		if e.OriginallyFrom == node || e.OriginallyTo == node {
			return false, nil
		}
		if e.CurrentFrom == node || e.CurrentTo == node {
			return false, nil
		}
	}
	if len(node.Edges) != 2 && len(node.Edges) != 1 {
		return false, nil
	}
	if edgeAbductions == nil && g.Direction(node.Container) == geo.NONE && isSmallForwardPeerChain(g, node) {
		return false, nil
	}
	if edgeAbductions == nil && isCompactCylinderTableStarNode(g, node) {
		return false, nil
	}
	if branch != nil {
		if branch.blocked {
			return false, nil
		}
		if branch.pivot != nil {
			// The edges have not changed, but a move may have made either diagonal.
			for _, e := range node.Edges {
				if node.Orientation(node.Adjacent(e)).IsDiagonal() {
					return false, nil
				}
			}
			return tryRotations(ctx, g, node, edgeAbductions, branch.pivot, branch.nodes, branch)
		}
	}
	reachabilityGuard, err := limits.NewWorkGuard(ctx, "TransposeReachability", limits.MaxEngineWorkUnits)
	if err != nil {
		return false, err
	}
	reachableFrom := func(start *layoutgraph.Node, includeContainers bool, ignore map[*layoutgraph.Node]struct{}) ([]*layoutgraph.Node, error) {
		return start.AllReachableNodesContext(includeContainers, false, true, ignore, reachabilityGuard)
	}

	// Need to account for this case too, whereby the container should be the one moving
	// ┌───────────┐           ┌────────────┐
	// │           │           │            │
	// │           │           │            │
	// │   ┌────┐  │           │    ┌───┐   │
	// │   │    │  │           │    │   │   │
	// │   │    ◄──┼───────────┼────┤   │   │
	// │   └────┘  │           │    └───┘   │
	// │           │           │            │
	// │           │           │            │
	// └───────────┘           └────────────┘
	//

	var transposeNodes []*layoutgraph.Node
	var centerNode *layoutgraph.Node
	if len(node.Edges) == 1 {
		nodeA := node.Adjacent(node.Edges[0])
		if nodeA.IsDescendantOf(node) || node.IsDescendantOf(nodeA) {
			return false, nil
		}
		if node.Orientation(nodeA).IsDiagonal() {
			return false, nil
		}
		ancestor := node.NearestSharedAncestor(nodeA)

		centerNode = nodeA
		if edgeAbductions == nil {
			curr := node
			for curr.OwningContainer() != ancestor {
				curr = curr.OwningContainer()
			}
			centerRoot := nodeA
			for centerRoot.OwningContainer() != ancestor {
				centerRoot = centerRoot.OwningContainer()
			}
			if g.Direction(ancestor) == geo.NONE && curr != centerRoot &&
				curr.IsContainer() && centerRoot.IsContainer() &&
				isIsolatedSwapPair(g, curr, centerRoot) {
				return false, nil
			}

			transposeNodes, err = reachableFrom(curr, false, map[*layoutgraph.Node]struct{}{nodeA: {}})
			if err != nil {
				return false, err
			}
			if slices.ContainsFunc(transposeNodes, nodeA.IsDescendantOf) {
				return false, nil
			}
		} else {
			transposeNodes = []*layoutgraph.Node{node}
		}
	} else {
		nodeA := node.Adjacent(node.Edges[0])
		nodeB := node.Adjacent(node.Edges[1])

		if nodeA.IsDescendantOf(node) || node.IsDescendantOf(nodeA) {
			return false, nil
		}
		if nodeB.IsDescendantOf(node) || node.IsDescendantOf(nodeB) {
			return false, nil
		}

		ancestorA := node.NearestSharedAncestor(nodeA)
		ancestorB := node.NearestSharedAncestor(nodeB)

		connectedToA, err := reachableFrom(nodeA, true, map[*layoutgraph.Node]struct{}{node: {}, ancestorA: {}})
		if err != nil {
			return false, err
		}
		if slices.Contains(connectedToA, nodeB) {
			if branch != nil {
				branch.blocked = true
			}
			return false, nil
		}

		nodeAOrientation := node.Orientation(nodeA)
		nodeBOrientation := node.Orientation(nodeB)

		if nodeAOrientation.IsDiagonal() || nodeBOrientation.IsDiagonal() {
			return false, nil
		}

		reachableNodesA, err := reachableFrom(nodeA, false, map[*layoutgraph.Node]struct{}{node: {}, ancestorA: {}})
		if err != nil {
			return false, err
		}
		reachableNodesB, err := reachableFrom(nodeB, false, map[*layoutgraph.Node]struct{}{node: {}, ancestorB: {}})
		if err != nil {
			return false, err
		}

		// Rotate the side with less nodes around the side with more nodes
		if len(reachableNodesA) >= len(reachableNodesB) {
			if edgeAbductions == nil {
				curr := node
				for curr.OwningContainer() != ancestorA {
					curr = curr.OwningContainer()
				}

				transposeNodes, err = reachableFrom(curr, false, map[*layoutgraph.Node]struct{}{nodeA: {}})
				if err != nil {
					return false, err
				}
				if slices.ContainsFunc(transposeNodes, nodeA.IsDescendantOf) {
					return false, nil
				}
			} else {
				transposeNodes = append(reachableNodesB, node)
			}

			centerNode = nodeA
		} else {
			if edgeAbductions == nil {
				curr := node
				for curr.OwningContainer() != ancestorB {
					curr = curr.OwningContainer()
				}

				transposeNodes, err = reachableFrom(curr, false, map[*layoutgraph.Node]struct{}{nodeB: {}})
				if err != nil {
					return false, err
				}
				if slices.ContainsFunc(transposeNodes, nodeB.IsDescendantOf) {
					return false, nil
				}
			} else {
				transposeNodes = append(reachableNodesA, node)
			}
			centerNode = nodeB
		}
	}
	if err := reachabilityGuard.Finish(); err != nil {
		return false, err
	}

	if branch != nil && len(transposeNodes) <= 96 {
		branch.pivot, branch.nodes = centerNode, transposeNodes
	}
	return tryRotations(ctx, g, node, edgeAbductions, centerNode, transposeNodes, branch)
}

func tryRotations(ctx context.Context, g *layoutgraph.Graph, node *layoutgraph.Node, edgeAbductions []*layoutgraph.EdgeAbduction, centerNode *layoutgraph.Node, transposeNodes []*layoutgraph.Node, branch *transposeBranch) (bool, error) {
	for _, n := range transposeNodes {
		if n.FixedOrigin() != nil {
			return false, nil
		}
	}

	calcLength := func() (float64, error) {
		if edgeAbductions == nil {
			return placementcost.EdgeLength(ctx, g, placementcost.EdgeLengthOptions{EdgeAbductions: nil, IncludeNodeSizes: true, EnforceMinimumGap: false, PenalizeDirection: true})
		}
		sum, err := placementcost.NodeEdgeLength(ctx, node, placementcost.EdgeLengthOptions{EdgeAbductions: edgeAbductions, IncludeNodeSizes: true, EnforceMinimumGap: false, PenalizeDirection: true})
		if err != nil {
			return 0, err
		}
		for _, e := range node.Edges {
			length, err := placementcost.NodeEdgeLength(ctx, node.Adjacent(e), placementcost.EdgeLengthOptions{EdgeAbductions: edgeAbductions, IncludeNodeSizes: true, EnforceMinimumGap: false, PenalizeDirection: true})
			if err != nil {
				return 0, err
			}
			sum += length
		}
		return sum, nil
	}

	// A local search can rule out new collisions or non-improving
	// scores before it pays to snapshot the graph. Every possible winner
	// still goes through the normal transaction and scoring path.
	mask := uint8(allRotations)
	var projection rotationProjection
	if branch != nil && edgeAbductions != nil && branch.pivot != nil && projection.prepare(g, node, branch) {
		mask = projection.unblocked(g, branch)
		if mask == 0 {
			return false, ctx.Err()
		}
	}
	bestLength, err := calcLength()
	if err != nil {
		return false, err
	}
	if projection.flat {
		mask = projection.improving(transposeNodes, mask, calcLength, bestLength)
		if mask == 0 {
			return false, ctx.Err()
		}
	}
	bestRotations := -1

	txn, err := g.NewRequestTransaction(ctx, layoutgraph.TransactionOptions{AffectContainers: true, StableStructure: true})
	if err != nil {
		return false, err
	}
	// The transaction never leaves this call.
	defer txn.Release()

	// One operation serves every trial: Commit runs it synchronously, and
	// rotations is set before each AddOp and not changed until the Commit
	// that runs it has returned.
	rotations := 0
	rotate := func() error {
		for _, n := range transposeNodes {
			rotateAround(n, g, centerNode, rotations, edgeAbductions != nil)
			if n.IsClusterVessel() {
				if _, err := optimizeCluster(ctx, g.Clusters[n], true); err != nil {
					return err
				}
			}
		}
		return nil
	}

	// Rotate all around
	for i := 0; i < 3; i++ {
		if mask&(1<<i) == 0 {
			continue
		}
		rotations = i + 1
		txn.AddOp(rotate)

		if err := txn.Commit(ctx); err == nil {
			length, scoreErr := calcLength()
			if scoreErr != nil {
				txn.Rollback()
				txn.Clear()
				return false, scoreErr
			}
			if geo.PrecisionCompare(length, bestLength, geo.PRECISION) < 0 {
				bestLength = length
				bestRotations = i + 1
			}
			txn.Rollback()
		} else if !layoutgraph.IsCandidateRejection(err) {
			return false, err
		}
		// Commit already rolled back any rejected rotation.
		txn.Clear()
	}

	if bestRotations != -1 {
		rotations = bestRotations
		txn.AddOp(rotate)
		if err := txn.Commit(ctx); err != nil {
			return false, err
		}
		return true, nil
	}

	return false, nil
}

// isSmallForwardPeerChain reports whether node belongs to a small (2..6 node)
// non-branching straight chain of leaves in an undirected container that has
// other disconnected sibling components, and every edge in the chain already
// flows forward along a single axis (all Top->Bottom or all Left->Right).
// Skipping transpose on such chains preserves sibling orientation harmony and
// prevents rotating clean catalog chains into L-shapes or backwards arrows
// without restricting transpose on larger or branching graphs.
func isSmallForwardPeerChain(g *layoutgraph.Graph, start *layoutgraph.Node) bool {
	if start == nil || start.IsContainer() {
		return false
	}
	container := start.Container
	siblings := g.Containers[container]
	if len(siblings) <= 2 {
		return false
	}
	comp := make([]*layoutgraph.Node, 0, 6)
	seen := make(map[*layoutgraph.Node]struct{}, 6)
	queue := []*layoutgraph.Node{start}
	seen[start] = struct{}{}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur.IsContainer() || len(cur.Edges) == 0 || len(cur.Edges) > 2 {
			return false
		}
		comp = append(comp, cur)
		if len(comp) > 6 {
			return false
		}
		for _, e := range cur.Edges {
			adj := cur.Adjacent(e)
			if adj == nil || adj == cur || adj.Container != container {
				return false
			}
			if _, ok := seen[adj]; !ok {
				seen[adj] = struct{}{}
				queue = append(queue, adj)
			}
		}
	}
	if len(comp) < 2 || len(siblings) <= len(comp) {
		return false
	}
	seenEdges := make(map[*layoutgraph.Edge]struct{}, len(comp))
	var axis geo.Orientation
	for _, n := range comp {
		for _, e := range n.Edges {
			if _, ok := seenEdges[e]; ok {
				continue
			}
			seenEdges[e] = struct{}{}
			from, to, directed := e.DirectedEndpoints()
			if !directed {
				return false
			}
			dir := from.Orientation(to).GetOpposite()
			if dir != geo.Bottom && dir != geo.Right {
				return false
			}
			if axis == geo.NONE {
				axis = dir
			} else if axis != dir {
				return false
			}
		}
	}
	return axis != geo.NONE
}

func rotateAround(n *layoutgraph.Node, g *layoutgraph.Graph, centerNode *layoutgraph.Node, times int, round bool) {
	for i := 0; i < times; i++ {
		target := rotationTarget(n, g, centerNode, *n.TopLeft, round)
		n.MoveAbsWithChildren(target.X, target.Y)
	}
}

func rotationTarget(n *layoutgraph.Node, g *layoutgraph.Graph, centerNode *layoutgraph.Node, origin geo.Point, round bool) geo.Point {
	nodeCenter := geo.Point{X: origin.X + n.Width/2, Y: origin.Y + n.Height/2}

	// Translate node center to origin
	translatedX := nodeCenter.X - centerNode.TopLeft.X - centerNode.Width/2
	translatedY := nodeCenter.Y - centerNode.TopLeft.Y - centerNode.Height/2

	// Rotate 90 degrees counterclockwise
	rotatedX := -translatedY
	rotatedY := translatedX

	// Translate back
	newCenterX := rotatedX + centerNode.TopLeft.X + centerNode.Width/2
	newCenterY := rotatedY + centerNode.TopLeft.Y + centerNode.Height/2

	// Calculate new top-left position
	newTopLeftX := math.Round(newCenterX - n.Width/2)
	newTopLeftY := math.Round(newCenterY - n.Height/2)

	if round {
		if int(newTopLeftX)%int(g.CellSize) != 0 {
			newTopLeftX = roundToNearestCellSize(newTopLeftX, g.CellSize)
		}
		if int(newTopLeftY)%int(g.CellSize) != 0 {
			newTopLeftY = roundToNearestCellSize(newTopLeftY, g.CellSize)
		}
	}

	return geo.Point{X: newTopLeftX, Y: newTopLeftY}
}
