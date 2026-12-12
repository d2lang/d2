package trees

import (
	"cmp"
	"context"
	"math"
	"strings"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
)

func extractTreesInContainer(g *layoutgraph.Graph, container *layoutgraph.Node, guard *limits.WorkGuard) (map[*layoutgraph.Node][]*layoutgraph.Tree, error) {
	containerNodes := g.Containers[container]
	nodeToTree := make(map[*layoutgraph.Node]*layoutgraph.Tree, len(containerNodes))
	var tables []*layoutgraph.Node
	for _, node := range containerNodes {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		if node == nil {
			return nil, treePreprocessBadState("tree container contains a nil node")
		}
		if node.IsTable() {
			tables = append(tables, node)
		}
		nodeToTree[node] = layoutgraph.NewTree(node)
	}

	// Terminal node: tree never reaches here, but roots can connect to graph here
	// Sentinel node: the node that a tree root is connected to
	isTerminal := make(map[*layoutgraph.Node]bool)
	sentinelToTreeRoots := make(map[*layoutgraph.Node][]*layoutgraph.Tree)
	sentinelToArrowheads := make(map[*layoutgraph.Node]map[layoutgraph.Arrowhead]struct{})

	// Column ports use the regular placement path. A table in another
	// component of this container does not constrain a disconnected tree.
	inScope := func(node *layoutgraph.Node) bool { return nodeToTree[node] != nil }
	for _, table := range tables {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		if isTerminal[table] {
			continue
		}
		connected, err := table.ReachableNodesContext(inScope, false, true, false, nil, guard)
		if err != nil {
			return nil, err
		}
		for _, node := range connected {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			isTerminal[node] = true
		}
	}
	// mark all containers as terminal so they aren't in trees
	for container := range g.Containers {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		isTerminal[container] = true
	}
	for vessel := range g.Sequences {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		isTerminal[vessel] = true
	}
	// if node has Nears, don't put it in a tree since placement doesn't work with both Nears and Trees
	// TODO: place trees early enough that they are restored before Near placement.
	for _, n := range g.Nodes {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		if len(n.Nears) > 0 || n.FixedTopLeft != nil {
			isTerminal[n] = true
		}
	}
	// Keep pre-laid-out nested diagram placeholders (e.g. grids/sequences) and
	// their direct anchored neighbors out of tree extraction so anchor-aware
	// placement can position them around specific internal child offsets.
	for _, n := range containerNodes {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		if !n.RigidSize {
			continue
		}
		hasAnchored := false
		for _, e := range n.Edges {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			if e.HasNestedAnchor() {
				hasAnchored = true
				break
			}
		}
		if !hasAnchored {
			continue
		}
		isTerminal[n] = true
		for _, e := range n.Edges {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			if !e.HasNestedAnchor() {
				continue
			}
			if adj := n.Adjacent(e); adj != nil && adj.Container == container {
				isTerminal[adj] = true
			}
		}
	}
	// Keep branching diamonds whose incident edges fit on their 4 corners
	// (<= 4 edges) and their direct neighbors out of single-port tree extraction
	// so each decision branch attaches to its own corner, while larger subtrees
	// hanging off those neighbors still extract normally.
	for _, n := range containerNodes {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		if !n.IsDiamond() || len(n.Edges) < 2 || len(n.Edges) > 4 {
			continue
		}
		if len(n.Edges) == 2 {
			// A degree-2 pass-through diamond (1 in, 1 out) lays out cleanly as a
			// straight chain in a tree; only keep 2-way forks/joins out of trees.
			if treeEdgeDirection(n, n.Edges[0]) != treeEdgeDirection(n, n.Edges[1]) {
				continue
			}
		}
		isTerminal[n] = true
		for _, e := range n.Edges {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			if adj := n.Adjacent(e); adj != nil && adj.Container == container {
				isTerminal[adj] = true
			}
		}
	}

	for {
		fringeNodes := make([]*layoutgraph.Node, 0)
		candidates, err := treeFringeNodes(containerNodes, guard)
		if err != nil {
			return nil, err
		}
		for _, fn := range candidates {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			if _, is := isTerminal[fn]; !is {
				fringeNodes = append(fringeNodes, fn)
			}
		}
		if len(fringeNodes) == 0 {
			break
		}

		for _, fn := range fringeNodes {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			// Note: fn can be marked terminal if it is the sentinel of another fringe node
			// in this set which has its incoming edge directions not matching the sentinel edge
			if _, is := isTerminal[fn]; is {
				continue
			}

			if len(fn.Edges) != 1 || fn.Edges[0] == nil {
				return nil, treePreprocessBadState("fringe node %d has invalid degree", fn.ID)
			}
			sentinelNode := fn.Adjacent(fn.Edges[0])
			if sentinelNode == nil {
				return nil, treePreprocessBadState("fringe node %d has no sentinel", fn.ID)
			}
			// if there are a pair of fringe nodes remaining, mark the first one as terminal and continue
			// otherwise both will have their tree nodes as children of each other
			if len(sentinelNode.Edges) == 1 && sentinelNode.Adjacent(sentinelNode.Edges[0]) == fn {
				if _, is := isTerminal[sentinelNode]; !is {
					isTerminal[fn] = true
					continue
				}
			}
			tree := nodeToTree[fn]
			if tree == nil {
				return nil, treePreprocessBadState("fringe node %d has no tree record", fn.ID)
			}
			tree.SentinelEdge = fn.Edges[0]

			if _, exists := sentinelToTreeRoots[sentinelNode]; !exists {
				sentinelToTreeRoots[sentinelNode] = make([]*layoutgraph.Tree, 0)
				sentinelToArrowheads[sentinelNode] = make(map[layoutgraph.Arrowhead]struct{})
			}

			ah := tree.SentinelEdge.ArrowheadTo(sentinelNode)

			sentinelToTreeRoots[sentinelNode] = append(sentinelToTreeRoots[sentinelNode], tree)
			sentinelToArrowheads[sentinelNode][ah] = struct{}{}

			if treeRoots, has := sentinelToTreeRoots[fn]; has {
				// Note: treeRoots may contain a terminal node if a root was marked from another direction leading to it
				treeRoots, err = filterTerminalTrees(treeRoots, isTerminal, guard)
				if err != nil {
					return nil, err
				}
				if len(treeRoots) == 0 {
					continue
				}
				directionCounts, err := countTreeDirections(treeRoots, guard)
				if err != nil {
					return nil, err
				}
				// the fringe node is terminal if it has incoming edges with more than one direction
				// or multiple different arrowheads
				if len(directionCounts) > 1 || len(sentinelToArrowheads[fn]) > 1 {
					isTerminal[fn] = true
				} else {
					// merge the roots with the fringe node tree
					for _, t := range treeRoots {
						if err := addTreeChild(tree, t, guard); err != nil {
							return nil, err
						}
					}

					_, hasUndirected := directionCounts[Undirected]
					sentinelEdgeDirection := treeEdgeDirection(fn, tree.SentinelEdge)
					_, hasSentinelDirection := directionCounts[sentinelEdgeDirection]
					// sentinel node is terminal if the fringe node's incoming edges don't match the edge to the sentinel node
					// a directed edge can merge with Undirected edges and an Undirected edge can merge with matching directed edges
					sentinelIsTerminal := !(hasUndirected || sentinelEdgeDirection == Undirected) && !hasSentinelDirection

					if sentinelIsTerminal {
						isTerminal[sentinelNode] = true
					}
				}
			}
		}

		for _, fn := range fringeNodes {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			if _, is := isTerminal[fn]; !is {
				if err := removeNodeFromGraph(fn, g, guard); err != nil {
					return nil, err
				}
				if err := disconnectTreeEdge(g, nodeToTree[fn].SentinelEdge, guard); err != nil {
					return nil, err
				}
				// remove node from container to children map
				if err := removeNodeFromContainer(g, container, fn, guard); err != nil {
					return nil, err
				}
			}
		}
	}

	terminalNodeToTreeRoots := make(map[*layoutgraph.Node][]*layoutgraph.Tree)
	// Note: sentinelToTreeRoots will only have nodes in this container, but can contain nodes in the tree.
	// by iterating over g.Nodes, we only consider the nodes remaining in the graph, and by checking
	// sentinelToTreeRoots, we get the tree roots connected to the nodes remaining in the graph
	for _, node := range g.Nodes {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		if treeRoots, has := sentinelToTreeRoots[node]; has {
			filteredRoots, err := filterTerminalTrees(treeRoots, isTerminal, guard)
			if err != nil {
				return nil, err
			}
			if len(filteredRoots) == 0 {
				continue
			}
			// if the sentinel is a sequence, we must keep it as is since it can't be inside the tree
			if _, is := g.Sequences[node]; is {
				terminalNodeToTreeRoots[node] = filteredRoots
			} else {
				rootSentinel, roots, err := handleTreeSubgraph(g, node, container, filteredRoots, guard)
				if err != nil {
					return nil, err
				}
				terminalNodeToTreeRoots[rootSentinel] = roots
			}
		}
	}

	if err := guard.Check(); err != nil {
		return nil, err
	}
	return terminalNodeToTreeRoots, nil
}

func extractTrees(g *layoutgraph.Graph, guard *limits.WorkGuard) (map[*layoutgraph.Node][]*layoutgraph.Tree, error) {
	// extract trees in the base graph (nil container) and in all containers
	terminalNodeToTreeRoots := make(map[*layoutgraph.Node][]*layoutgraph.Tree)
	// TODO: investigate why this has to be in RDFSOrder
	containerOrder, err := treeContainerRDFSOrder(g, nil, guard)
	if err != nil {
		return nil, err
	}
	containerOrder = append(containerOrder, nil)
	// Check the endpoints once even when there are no leaves and no
	// adjacency lookup is needed. Extraction only removes edges.
	for _, edge := range g.Edges {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		if edge == nil || edge.From == nil || edge.To == nil {
			return nil, treePreprocessBadState("tree preprocessing encountered an edge with missing endpoints")
		}
	}

	for _, container := range containerOrder {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		// A tree sentinel would make the entire connected component ineligible
		// for the layered placement requested on this container.
		if g.ForcesHierarchy(container) {
			continue
		}
		containerTrees, err := extractTreesInContainer(g, container, guard)
		if err != nil {
			return nil, err
		}
		for rootSentinel, roots := range containerTrees {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			terminalNodeToTreeRoots[rootSentinel] = roots
		}
	}

	return terminalNodeToTreeRoots, nil
}

// handleTreeSubgraph merges tree parts that share an internal root sentinel.
// Entire tree subgraphs can produce multiple parts because extraction assumes
// every tree is attached to a non-tree core.
func handleTreeSubgraph(g *layoutgraph.Graph, rootSentinel, container *layoutgraph.Node, roots []*layoutgraph.Tree, guard *limits.WorkGuard) (*layoutgraph.Node, []*layoutgraph.Tree, error) {
	// if rootSentinel has connections after extract trees it isn't a subgraph,
	//  and if there isn't more than 1 tree root there aren't any parts to merge
	if !(len(rootSentinel.Edges) == 0 && len(roots) > 1) {
		return rootSentinel, roots, nil
	}
	// A fixed junction must stay in the placement graph when its branches are restored.
	if rootSentinel.IsContainer() || rootSentinel.FixedTopLeft != nil {
		return rootSentinel, roots, nil
	}
	// Keep any junction participating in a near relationship out of merged
	// trees so placement can still position its near peer next to it.
	if len(rootSentinel.Nears) > 0 {
		return rootSentinel, roots, nil
	}

	var newRootSentinel *layoutgraph.Node
	var newTreeRoot *layoutgraph.Tree
	// Of the roots connecting to rootSentinel, each can only possibly lead to the root of a merged tree if
	//   the directions are valid for a tree.
	// e.g. with 1 root via an outward edge and 2 roots via inward edges,
	//   only the outward edge root could possibly lead to the root of a single merged tree.
	// Example     ┌───┐
	//             │ 1 ├...?
	//             └─┬─┘
	//      ...?     │
	//     ┌─┴─┐   ┌─▼─┐   ┌───┐
	//     │ 2 ◄───┤gN ◄───┤ 3 ├...?
	//     └───┘   └───┘   └───┘
	// Here only the root 2 could possibly be the root of the merged tree (due to edge directions)
	candidateRoots, err := candidateTreeRoots(roots, guard)
	if err != nil {
		return nil, nil, err
	}
	for _, candidateRoot := range candidateRoots {
		if err := guard.Step(); err != nil {
			return nil, nil, err
		}
		// if the root tree is a line, then it can be the merged tree root
		newRoot, err := treeEndOfLine(candidateRoot, guard)
		if err != nil {
			return nil, nil, err
		}
		if newRoot != nil {
			// We just need to join the other roots as children of a new Tree for rootSentinel,
			jointNode := layoutgraph.NewTree(rootSentinel)
			for _, otherRoot := range roots {
				if err := guard.Step(); err != nil {
					return nil, nil, err
				}
				if otherRoot != newRoot {
					if err := addTreeChild(jointNode, otherRoot, guard); err != nil {
						return nil, nil, err
					}
				}
			}

			// Note: the root's Sentinel Edge is overwritten by reversing the chain, so we have to record it beforehand
			edgeToRootSentinel := candidateRoot.SentinelEdge
			//   flip the tree nodes along the root,
			if err := reverseTreeChain(candidateRoot, guard); err != nil {
				return nil, nil, err
			}
			//   and connect the node and the flipped chain together.
			if err := addTreeChild(candidateRoot, jointNode, guard); err != nil {
				return nil, nil, err
			}
			jointNode.SentinelEdge = edgeToRootSentinel

			newRootSentinel = newRoot.Node
			newTreeRoot = newRoot.Children[0]
			newTreeRoot.Parent = nil
			break
		}
	}

	if newRootSentinel != nil && newTreeRoot != nil {
		if err := removeNodeFromGraph(rootSentinel, g, guard); err != nil {
			return nil, nil, err
		}
		g.AddNodeUnchecked(newRootSentinel)
		if err := guard.Step(); err != nil {
			return nil, nil, err
		}

		filtered := make([]*layoutgraph.Node, 0)
		for _, n := range g.Containers[container] {
			if err := guard.Step(); err != nil {
				return nil, nil, err
			}
			if n == rootSentinel {
				continue
			}
			filtered = append(filtered, n)
		}
		filtered = append(filtered, newRootSentinel)
		g.Containers[container] = filtered

		return newRootSentinel, []*layoutgraph.Tree{newTreeRoot}, nil
	}
	return rootSentinel, roots, nil
}

// prepare tree for operation defined to Bottom, when we want it to work for the provided orientation
// Note: must also call after the operation to cancel out the effects of this function
func invertOrientationToBottom(t *layoutgraph.Tree, orientation geo.Orientation, guard *limits.WorkGuard) error {
	switch orientation {
	case geo.Top:
		return flip(t, guard)
	case geo.Right:
		return swapDimensions(t, guard)
	case geo.Left:
		if err := swapDimensions(t, guard); err != nil {
			return err
		}
		return flip(t, guard)
	}
	return guard.Check()
}

func constructToOrientation(placementTree *layoutgraph.Tree, orientation geo.Orientation, guard *limits.WorkGuard) error {
	if err := setOrientation(placementTree, orientation, guard); err != nil {
		return err
	}
	if err := invertOrientationToBottom(placementTree, orientation, guard); err != nil {
		return err
	}
	if err := layoutTree(placementTree, guard); err != nil {
		return err
	}
	if err := centerAlignChildren(placementTree, guard); err != nil {
		return err
	}
	return invertOrientationToBottom(placementTree, orientation, guard)
}

func treePlacementFixedOrigin(g *layoutgraph.Graph, container *layoutgraph.Node, guard *limits.WorkGuard) (*geo.Point, error) {
	for _, node := range g.Nodes {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		if node == nil {
			return nil, treePreprocessBadState("tree placement encountered a nil graph node")
		}
		if node.EffectiveContainer() != container {
			continue
		}
		if point := node.FixedOrigin(); point != nil {
			return point, nil
		}
	}
	return nil, nil
}

func placeAtOrientationGuarded(ctx context.Context, g *layoutgraph.Graph, placementTree *layoutgraph.Tree, orientation geo.Orientation, guard *limits.WorkGuard) (float64, error) {
	ctx = layoutgraph.ContextWithTransactionWorkGuard(ctx, guard)
	if placementTree == nil || placementTree.Node == nil || placementTree.Node.TopLeft == nil {
		return 0, treePreprocessBadState("tree placement encountered an incomplete placement tree")
	}
	if err := guard.Finish(); err != nil {
		return 0, err
	}
	positionOf := func(n *layoutgraph.Node) float64 {
		switch orientation {
		case geo.Left:
			return n.TopLeft.X
		case geo.Right:
			return n.TopLeft.X + n.Width
		case geo.Top:
			return n.TopLeft.Y
		default:
			return n.TopLeft.Y + n.Height
		}
	}
	moveTree := func(from, to float64) error {
		dx := 0.0
		dy := 0.0
		switch {
		case orientation == geo.Left || orientation == geo.Right:
			dx = math.Round(to - from)
		case orientation == geo.Top || orientation == geo.Bottom:
			dy = math.Round(to - from)
		}
		for _, child := range placementTree.Children {
			if err := guard.Step(); err != nil {
				return err
			}
			if err := offsetSubtree(child, dx, dy, guard); err != nil {
				return err
			}
		}
		return guard.Finish()
	}
	isFurtherOut := func(a, b float64) bool {
		if orientation == geo.Left || orientation == geo.Top {
			return a < b
		} else {
			return a > b
		}
	}

	// 0. Find the root position and border position
	rootPosition := positionOf(placementTree.Node)
	borderPosition := rootPosition
	descendants, err := treeDescendants(placementTree, guard)
	if err != nil {
		return 0, err
	}
	isNodeOfTree := make(map[*layoutgraph.Node]struct{}, len(descendants)+1)
	isNodeOfTree[placementTree.Node] = struct{}{}
	for _, descendant := range descendants {
		if err := guard.Step(); err != nil {
			return 0, err
		}
		isNodeOfTree[descendant.Node] = struct{}{}
	}
	for _, n := range g.Nodes {
		if err := guard.Step(); err != nil {
			return 0, err
		}
		if n == nil || n.TopLeft == nil {
			return 0, treePreprocessBadState("tree placement encountered an incomplete graph node")
		}
		if _, is := isNodeOfTree[n]; !is {
			position := positionOf(n)
			if isFurtherOut(position, borderPosition) {
				borderPosition = position
			}
		}
	}

	// 1. Move the tree to the starting border position
	//   we could include the obstacle(s) at the border to find this state, but we also want to
	//   start the transaction attempts from here since there will not be any existing overlaps
	currentBestPosition := borderPosition
	currentBestDistance := math.Abs(currentBestPosition - rootPosition)

	if err := moveTree(0, borderPosition); err != nil {
		return 0, err
	}
	// if there are fixed nodes in the container, there shouldn't be any negative coordinates in the initial placement
	fixedOrigin, err := treePlacementFixedOrigin(g, placementTree.Node.EffectiveContainer(), guard)
	if err != nil {
		return 0, err
	}
	if fixedOrigin != nil {
		hasNegative := false
		placementNodes := append([]*layoutgraph.Tree{placementTree}, descendants...)
		for _, tree := range placementNodes {
			if err := guard.Step(); err != nil {
				return 0, err
			}
			if tree.Node.TopLeft.X < fixedOrigin.X || tree.Node.TopLeft.Y < fixedOrigin.Y {
				hasNegative = true
				break
			}
		}
		if hasNegative {
			currentBestDistance = math.Inf(1)
		}
	}

	// 2a. find nodes between the root and the border to find placement options closer to the root node
	//     we will try to place the tree next to each of these to find the best option
	obstaclePositions := make([]float64, 0)
	for _, n := range g.Nodes {
		if err := guard.Step(); err != nil {
			return 0, err
		}
		if _, is := isNodeOfTree[n]; !is {
			position := positionOf(n)
			if isFurtherOut(borderPosition, position) && isFurtherOut(position, rootPosition) {
				obstaclePositions = append(obstaclePositions, position)
			}
		}
	}
	// 2b. We add the root position as an option and we start at the border for the edge cases, other obstacles are in-between
	obstaclePositions = append(obstaclePositions, rootPosition)

	txn, err := g.NewRequestTransaction(ctx, layoutgraph.TransactionOptions{})
	if err != nil {
		return 0, err
	}
	for _, obstaclePosition := range obstaclePositions {
		if err := guard.Step(); err != nil {
			return 0, err
		}
		// 2c. Try moving the tree next to each obstacle
		txn.AddOp(func() error {
			return moveTree(currentBestPosition, obstaclePosition)
		})
		// 2d. Undo if overlapping or too close to other nodes
		if err := txn.Commit(ctx); err != nil {
			txn.Clear()
			if layoutgraph.IsCandidateRejection(err) {
				continue
			}
			return 0, err
		}
		if err := guard.Finish(); err != nil {
			txn.Clear()
			return 0, err
		}

		// 2e. Keep this position if it is closer to the root, otherwise undo the movement
		obstacleDistance := math.Abs(obstaclePosition - rootPosition)
		if obstacleDistance < currentBestDistance {
			currentBestPosition = obstaclePosition
			currentBestDistance = obstacleDistance
			if err := txn.UpdateState(); err != nil {
				txn.Clear()
				return 0, err
			}
		} else {
			txn.Rollback()
		}
		txn.Clear()
	}

	if err := guard.Finish(); err != nil {
		return 0, err
	}
	return currentBestDistance, nil
}

// trees look nicer due to their internal relative placement and consistent edges, but they
// have the drawback of fixed placement options on the sides of the rootSentinel its connected to
// when the tree doesn't branch at all, we'd prefer to have node placement since there's little benefit to tree placement
func putBackNonBranchingTrees(g *layoutgraph.Graph, guard *limits.WorkGuard) error {
	containerOrder, err := treeContainerRDFSOrder(g, nil, guard)
	if err != nil {
		return err
	}
	containerOrder = append(containerOrder, nil)
	for _, container := range containerOrder {
		if err := guard.Step(); err != nil {
			return err
		}
		containerNodes := g.Containers[container]
		for _, node := range containerNodes {
			if err := guard.Step(); err != nil {
				return err
			}
			roots, has := g.Trees[node]
			if !has {
				continue
			}
			if len(roots) == 0 {
				return treePreprocessBadState("tree sentinel %d has no roots", node.ID)
			}
			isolated, err := isIsolatedTreeGuarded(g, node, guard)
			if err != nil {
				return err
			}
			firstBranches := false
			if isolated && len(roots) == 1 {
				firstBranches, err = treeBranches(roots[0], guard)
				if err != nil {
					return err
				}
			}
			if isolated && (len(roots) > 1 || firstBranches) {
				// if it is a branching isolated tree, don't put back its roots
				_, isVessel := g.Sequences[node]
				// for a sequence vessel sentinel: put non-branching roots back since tree placement
				// isn't tailored for sequences so it's only worth keeping branching roots
				if !isVessel {
					continue
				}
			}
			branchingRoots := make([]*layoutgraph.Tree, 0, len(roots))
			for _, root := range roots {
				if err := guard.Step(); err != nil {
					return err
				}
				branches, err := treeBranches(root, guard)
				if err != nil {
					return err
				}
				if !branches {
					reconnectionTree := layoutgraph.NewTree(node)
					if err := addTreeChild(reconnectionTree, root, guard); err != nil {
						return err
					}
					if err := reconnectTreeGuarded(g, reconnectionTree, container, guard); err != nil {
						return err
					}
				} else {
					branchingRoots = append(branchingRoots, root)
				}
			}
			if len(branchingRoots) > 0 {
				g.Trees[node] = branchingRoots
			} else {
				delete(g.Trees, node)
			}
		}
	}
	return guard.Check()
}

func preprocessTreesWithWorkLimit(ctx context.Context, g *layoutgraph.Graph, workLimit int64) (err error) {
	if err := layoutgraph.Validate(ctx, treePreprocessLocation, g); err != nil {
		return err
	}
	guard, err := newWorkGuard(ctx, treePreprocessLocation)
	if err != nil {
		return err
	}
	guard.SetLimit(workLimit)

	state := layoutgraph.NewGraphStateSnapshot(layoutgraph.GraphStateSnapshotOptions{
		CaptureTopology:   true,
		CaptureEdgeRoutes: true,
	})
	if err := state.UpdateWithWorkGuard(g, guard); err != nil {
		return err
	}
	rollback := &layoutgraph.Transaction{Graph: g, PriorGraphState: state}
	complete := false
	defer func() {
		if !complete {
			rollback.Rollback()
		}
	}()

	trees, err := extractTrees(g, guard)
	if err != nil {
		return err
	}
	g.Trees = trees
	if err := guard.Step(); err != nil {
		return err
	}
	if err := guard.Check(); err != nil {
		return err
	}
	if err := putBackNonBranchingTrees(g, guard); err != nil {
		return err
	}
	if err := buildNodeToTreeGuarded(g, guard); err != nil {
		return err
	}
	if err := guard.Finish(); err != nil {
		return err
	}
	complete = true
	return nil
}

func Preprocess(ctx context.Context, g *layoutgraph.Graph) error {
	return preprocessTreesWithWorkLimit(ctx, g, limits.MaxEngineWorkUnits)
}

// if width >= height this is the aspect ratio, otherwise it is 1/the aspect ratio
// this way the value is always >= 1, and 1:10 has the same value as 10:1
func normalizedAspectRatio(g *layoutgraph.Graph, guard *limits.WorkGuard) (float64, error) {
	ratio, _, _, err := normalizedAspectRatioAndBounds(g, guard)
	return ratio, err
}

func normalizedAspectRatioAndBounds(g *layoutgraph.Graph, guard *limits.WorkGuard) (float64, *geo.Point, *geo.Point, error) {
	// BoundingBox has no guard parameter and may inspect every peer node while
	// resolving outside labels. Charge its node-pair and route-point traversal
	// here so cancellation and the aggregate work limit cover the calculation.
	for _, node := range g.Nodes {
		if err := guard.Step(); err != nil {
			return 0, nil, nil, err
		}
		if node == nil || node.TopLeft == nil {
			return 0, nil, nil, treePreprocessBadState("tree placement encountered an incomplete graph node")
		}
		for range g.Nodes {
			if err := guard.Step(); err != nil {
				return 0, nil, nil, err
			}
		}
	}
	for _, edge := range g.Edges {
		if err := guard.Step(); err != nil {
			return 0, nil, nil, err
		}
		if edge == nil {
			return 0, nil, nil, treePreprocessBadState("tree placement encountered a nil graph edge")
		}
		for _, point := range edge.Points {
			if err := guard.Step(); err != nil {
				return 0, nil, nil, err
			}
			if point == nil {
				return 0, nil, nil, treePreprocessBadState("tree placement encountered a nil route point")
			}
		}
	}
	tl, br := g.BoundingBox()
	if tl == nil || br == nil {
		return 0, nil, nil, treePreprocessBadState("tree placement could not compute a graph bounding box")
	}
	if err := guard.Finish(); err != nil {
		return 0, nil, nil, err
	}
	width := br.X - tl.X
	height := br.Y - tl.Y
	if width >= height {
		return width / height, tl, br, nil
	}
	return height / width, tl, br, nil
}

// reconnect tree to the graph with the best placement we can find
func placeTree(ctx context.Context, g *layoutgraph.Graph, placementTree *layoutgraph.Tree, container *layoutgraph.Node, existingPlacements map[geo.Orientation]bool, obstacles []geo.Box, guard *limits.WorkGuard) (geo.Orientation, error) {
	// 0. initialize TopLeft to non-nil for placement
	descendants, err := treeDescendants(placementTree, guard)
	if err != nil {
		return 0, err
	}
	for _, t := range descendants {
		if err := guard.Step(); err != nil {
			return 0, err
		}
		t.Node.TopLeft = new(geo.Point)
		if err := guard.Finish(); err != nil {
			return 0, err
		}
	}

	// 1. restore the tree to the graph
	if err := reconnectTreeGuarded(g, placementTree, container, guard); err != nil {
		return 0, err
	}

	// 2. find the best orientation to place the tree close to the root node
	var bestOrientation geo.Orientation
	hasBest := false
	bestOverlaps := math.MaxInt
	bestDistance := math.Inf(1)
	bestRatio := math.Inf(1)

	defaultOrder := []geo.Orientation{geo.Bottom, geo.Top, geo.Left, geo.Right}
	order := []geo.Orientation{}

	isIsolatedTree, err := isIsolatedTreeGuarded(g, placementTree.Node, guard)
	if err != nil {
		return bestOrientation, err
	}
	fixedOrigin, err := treePlacementFixedOrigin(g, placementTree.Node.EffectiveContainer(), guard)
	if err != nil {
		return bestOrientation, err
	}
	if isIsolatedTree && len(existingPlacements) == 1 && len(obstacles) == 0 && g.Direction(container) == geo.NONE && fixedOrigin == nil {
		for _, o := range defaultOrder {
			if _, in := existingPlacements[o]; in {
				bestOrientation = o.GetOpposite()
				break
			}
		}
	} else {
		// for isolated trees, don't place on the same side as an already placed tree
		if isIsolatedTree {
			for _, o := range defaultOrder {
				if _, in := existingPlacements[o]; in {
					continue
				}
				order = append(order, o)
			}
			if len(order) == 0 {
				// we ran out of unused sides
				order = defaultOrder
			}
		} else {
			order = defaultOrder
		}

		direction := g.Direction(container)
		if direction != geo.NONE {
			// The orientation places the tree branches relative to the root.
			// An incoming branch therefore sits upstream of the root.
			incoming := len(placementTree.Children) > 0
			for _, child := range placementTree.Children {
				if err := guard.Step(); err != nil {
					return bestOrientation, err
				}
				if treeEdgeDirection(placementTree.Node, child.SentinelEdge) != Inwards {
					incoming = false
					break
				}
			}
			if incoming {
				direction = direction.GetOpposite()
			}
		}
		for _, orientation := range order {
			if err := guard.Step(); err != nil {
				return bestOrientation, err
			}
			if err := constructToOrientation(placementTree, orientation, guard); err != nil {
				return bestOrientation, err
			}
			distance, err := placeAtOrientationGuarded(ctx, g, placementTree, orientation, guard)
			if err != nil {
				return bestOrientation, err
			}
			ratio, tl, br, err := normalizedAspectRatioAndBounds(g, guard)
			if err != nil {
				return bestOrientation, err
			}
			obstacleOverlaps := 0
			if len(obstacles) > 0 && tl != nil && br != nil {
				var boxX, boxY, boxW, boxH float64
				if fixedOrigin == nil {
					// Without a fixed child anchoring local coordinates, FitToGraph
					// shifts the container's children to start at (0, 0).
					boxX, boxY = 0, 0
					boxW, boxH = br.X-tl.X, br.Y-tl.Y
				} else {
					// Project graph bounds into the container's local frame anchored
					// at fixedOrigin so obstacles match FitToGraph's fixedBounds().
					boxX = math.Min(0, tl.X-fixedOrigin.X)
					boxY = math.Min(0, tl.Y-fixedOrigin.Y)
					boxW = (br.X - fixedOrigin.X) - boxX
					boxH = (br.Y - fixedOrigin.Y) - boxY
				}
				boundsBox := geo.Box{
					TopLeft: geo.NewPoint(boxX, boxY),
					Width:   boxW,
					Height:  boxH,
				}
				for _, o := range obstacles {
					if err := guard.Step(); err != nil {
						return bestOrientation, err
					}
					if o.TopLeft != nil && o.Width > 0 && o.Height > 0 && boundsBox.Overlaps(o) {
						obstacleOverlaps++
					}
				}
			}

			// slightly favor the container direction
			if orientation != direction {
				distance += directionPenalty
			}

			valid := !math.IsInf(distance, 1)
			bestValid := !math.IsInf(bestDistance, 1)
			if !hasBest ||
				(valid && !bestValid) ||
				(valid == bestValid && obstacleOverlaps < bestOverlaps) ||
				(valid == bestValid && obstacleOverlaps == bestOverlaps && distance < bestDistance) ||
				(valid == bestValid && obstacleOverlaps == bestOverlaps && distance == bestDistance && ratio < bestRatio) {
				hasBest = true
				bestOrientation = orientation
				bestOverlaps = obstacleOverlaps
				bestDistance = distance
				bestRatio = ratio
			}
		}
	}

	// 3. place using the best orientation
	if err := guard.Step(); err != nil {
		return bestOrientation, err
	}
	if err := constructToOrientation(placementTree, bestOrientation, guard); err != nil {
		return bestOrientation, err
	}
	if _, err := placeAtOrientationGuarded(ctx, g, placementTree, bestOrientation, guard); err != nil {
		return bestOrientation, err
	}

	if err := positionTreeEdgeLabels(placementTree, isIsolatedTree, guard); err != nil {
		return bestOrientation, err
	}
	return bestOrientation, nil
}

func positionTreeEdgeLabels(placementTree *layoutgraph.Tree, isIsolatedTree bool, guard *limits.WorkGuard) (err error) {
	orientation := placementTree.Orientation
	if err := invertOrientationToBottom(placementTree, orientation, guard); err != nil {
		return err
	}
	defer func() {
		restoreErr := invertOrientationToBottom(placementTree, orientation, guard)
		if err == nil {
			err = restoreErr
		}
	}()

	var labelTrees []*layoutgraph.Tree
	for _, root := range placementTree.Children {
		if err := guard.Step(); err != nil {
			return err
		}
		// if it is an isolated tree, we also position the root's sentinel edge label (because we route it in an s-shape)
		if isIsolatedTree {
			labelTrees = append(labelTrees, root)
		} else {
			for _, child := range root.Children {
				if err := guard.Step(); err != nil {
					return err
				}
				labelTrees = append(labelTrees, child)
			}
		}
	}
	for _, tree := range labelTrees {
		if err := guard.Step(); err != nil {
			return err
		}
		if err := validateBottomOrientation(tree, guard); err != nil {
			return err
		}
	}
	for _, tree := range labelTrees {
		if err := guard.Step(); err != nil {
			return err
		}
		if err := positionEdgeLabels(tree, guard); err != nil {
			return err
		}
	}
	return guard.Finish()
}

func placeTrees(ctx context.Context, g *layoutgraph.Graph, container *layoutgraph.Node, guard *limits.WorkGuard) error {
	return placeTreesWithObstacles(ctx, g, container, nil, guard)
}

func placeTreesWithObstacles(ctx context.Context, g *layoutgraph.Graph, container *layoutgraph.Node, obstacles []geo.Box, guard *limits.WorkGuard) error {
	placementTrees, err := buildPlacementTrees(g, guard)
	if err != nil {
		return err
	}
	treeSizes := make(map[*layoutgraph.Tree]int, len(placementTrees))
	for _, placementTree := range placementTrees {
		size, err := treeSize(placementTree, guard)
		if err != nil {
			return err
		}
		treeSizes[placementTree] = size
	}
	// Sorting cannot return an error from its comparator. Charge a stable
	// n*ceil(log2(n)) upper bound first, one step at a time, so sorting remains
	// covered by the same overflow-safe aggregate budget.
	for width := 1; width < len(placementTrees); {
		for range placementTrees {
			if err := guard.Step(); err != nil {
				return err
			}
		}
		if width > len(placementTrees)/2 {
			break
		}
		width *= 2
	}
	// Note: we sort placementTrees so larger trees are placed first and to have a deterministic order
	xsort.Func(placementTrees, func(a, b *layoutgraph.Tree) int {
		if order := cmp.Compare(treeSizes[b], treeSizes[a]); order != 0 {
			return order
		}
		// We compare each placement tree's first child's ID, since placement tree roots can be the same rootSentinel (if a rootSentinel has multiple roots).
		return cmp.Compare(a.Children[0].Node.ID, b.Children[0].Node.ID)
	})
	// record placement sides to prevent repeats in isolated trees
	rootSentinelPlacements := make(map[*layoutgraph.Node]map[geo.Orientation]bool)
	for _, placementTree := range placementTrees {
		if err := guard.Step(); err != nil {
			return err
		}
		if _, in := rootSentinelPlacements[placementTree.Node]; !in {
			rootSentinelPlacements[placementTree.Node] = make(map[geo.Orientation]bool)
		}
		placedOrientation, err := placeTree(ctx, g, placementTree, container, rootSentinelPlacements[placementTree.Node], obstacles, guard)
		if err != nil {
			return err
		}
		rootSentinelPlacements[placementTree.Node][placedOrientation] = true
		if err := guard.Finish(); err != nil {
			return err
		}
	}
	// disconnect from placement tree
	for _, rootSentinel := range g.Nodes {
		if err := guard.Step(); err != nil {
			return err
		}
		for _, root := range g.Trees[rootSentinel] {
			if err := guard.Step(); err != nil {
				return err
			}
			root.Parent = nil
			if err := guard.Finish(); err != nil {
				return err
			}
		}
	}
	return guard.Check()
}

func placeTreesWithWorkLimit(ctx context.Context, g *layoutgraph.Graph, container *layoutgraph.Node, workLimit int64) error {
	return placeTreesWithObstaclesWorkLimit(ctx, g, container, nil, workLimit)
}

func placeTreesWithObstaclesWorkLimit(ctx context.Context, g *layoutgraph.Graph, container *layoutgraph.Node, obstacles []geo.Box, workLimit int64) error {
	if err := layoutgraph.Validate(ctx, "PlaceTrees", g); err != nil {
		return err
	}
	guard, err := newWorkGuard(ctx, "PlaceTrees")
	if err != nil {
		return err
	}
	guard.SetLimit(workLimit)

	// Without a tree root among g.Nodes, placeTrees only charges its two node
	// scans and changes nothing, so a rollback could only restore identical
	// values: the snapshot is charged exactly but not taken.
	if !hasTreeRootSentinel(g) {
		tracked, err := layoutgraph.ChargeTopologySnapshot(g, guard, container)
		if err != nil {
			return err
		}
		if container != nil && !tracked {
			return treePreprocessBadState("cannot place trees into an unknown container")
		}
		if err := placeTreesWithObstacles(ctx, g, container, obstacles, guard); err != nil {
			return err
		}
		return guard.Finish()
	}

	state := layoutgraph.NewGraphStateSnapshot(layoutgraph.GraphStateSnapshotOptions{
		CaptureTopology:   true,
		CaptureEdgeRoutes: true,
	})
	if err := state.UpdateWithWorkGuard(g, guard); err != nil {
		return err
	}
	if container != nil {
		if !state.TracksNode(container) {
			return treePreprocessBadState("cannot place trees into an unknown container")
		}
	}
	rollback := &layoutgraph.Transaction{Graph: g, PriorGraphState: state}
	complete := false
	defer func() {
		if !complete {
			rollback.Rollback()
		}
	}()

	if err := placeTreesWithObstacles(ctx, g, container, obstacles, guard); err != nil {
		return err
	}
	if err := guard.Finish(); err != nil {
		return err
	}
	complete = true
	return nil
}

// hasTreeRootSentinel reports whether any g.Nodes entry keys g.Trees, the
// only case in which placeTrees builds placement trees or detaches roots.
func hasTreeRootSentinel(g *layoutgraph.Graph) bool {
	if len(g.Trees) == 0 {
		return false
	}
	for _, node := range g.Nodes {
		if _, has := g.Trees[node]; has {
			return true
		}
	}
	return false
}

func Place(ctx context.Context, g *layoutgraph.Graph, container *layoutgraph.Node) error {
	return placeTreesWithObstaclesWorkLimit(ctx, g, container, nil, limits.MaxPlaceTreesWorkUnits)
}

func PlaceWithObstacles(ctx context.Context, g *layoutgraph.Graph, container *layoutgraph.Node, obstacles []geo.Box) error {
	return placeTreesWithObstaclesWorkLimit(ctx, g, container, obstacles, limits.MaxPlaceTreesWorkUnits)
}

// sortedTreeDirections returns the directions of an isolated tree's roots in
// a fixed order (Outwards, Inwards, Bidirectional, then any other by name).
// isolatedPlacementGroups creates the placement groups in this order, and the
// order decides which group undirected roots merge with on ties and how the
// trees are laid out: in map order the layout varied from run to run (in the
// original too).
func sortedTreeDirections(byDirection map[TreeEdgeDirection][]*layoutgraph.Tree) []TreeEdgeDirection {
	rank := func(direction TreeEdgeDirection) int {
		switch direction {
		case Outwards:
			return 0
		case Inwards:
			return 1
		case Bidirectional:
			return 2
		}
		return 3
	}
	directions := make([]TreeEdgeDirection, 0, len(byDirection))
	for direction := range byDirection {
		directions = append(directions, direction)
	}
	xsort.Func(directions, func(a, b TreeEdgeDirection) int {
		if c := cmp.Compare(rank(a), rank(b)); c != 0 {
			return c
		}
		return strings.Compare(string(a), string(b))
	})
	return directions
}

func buildPlacementTrees(g *layoutgraph.Graph, guard *limits.WorkGuard) ([]*layoutgraph.Tree, error) {
	var placementTrees []*layoutgraph.Tree
	for _, rootSentinel := range g.Nodes {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		roots, has := g.Trees[rootSentinel]
		if !has {
			// not actually a rootSentinel
			continue
		}

		isIsolated, err := isIsolatedTreeGuarded(g, rootSentinel, guard)
		if err != nil {
			return nil, err
		}
		if isIsolated {
			// for an isolated tree and we should try to place all the matching roots together
			groups, err := isolatedPlacementGroups(rootSentinel, roots, guard)
			if err != nil {
				return nil, err
			}
			for _, group := range groups {
				placementTree := layoutgraph.NewTree(rootSentinel)
				for _, root := range group {
					if err := addTreeChild(placementTree, root, guard); err != nil {
						return nil, err
					}
				}
				placementTrees = append(placementTrees, placementTree)
			}
		} else {
			for _, root := range roots {
				if err := guard.Step(); err != nil {
					return nil, err
				}
				// For placement, create a tree node with the rootSentinel connected to the tree root
				placementTree := layoutgraph.NewTree(rootSentinel)
				if err := addTreeChild(placementTree, root, guard); err != nil {
					return nil, err
				}
				placementTrees = append(placementTrees, placementTree)
			}
		}
	}
	return placementTrees, guard.Check()
}

// isolatedPlacementGroups divides the roots of an isolated tree into the
// groups that are placed together, each on one side of rootSentinel. Roots
// share a group when their branches point the same way and their connections
// end in the same arrowhead at rootSentinel. Undirected roots join the largest
// group whose connections have no arrowhead there, or form a group of their own.
func isolatedPlacementGroups(rootSentinel *layoutgraph.Node, roots []*layoutgraph.Tree, guard *limits.WorkGuard) ([][]*layoutgraph.Tree, error) {
	byDirection, err := rootsByTreeDirection(roots, guard)
	if err != nil {
		return nil, err
	}
	undirected := byDirection[Undirected]
	delete(byDirection, Undirected)
	var groups [][]*layoutgraph.Tree
	for _, direction := range sortedTreeDirections(byDirection) {
		byArrowhead := make(map[layoutgraph.Arrowhead]int)
		for _, root := range byDirection[direction] {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			if root == nil || root.SentinelEdge == nil {
				return nil, treePreprocessBadState("tree placement encountered an incomplete root")
			}
			arrowhead := root.SentinelEdge.ArrowheadTo(rootSentinel)
			index, has := byArrowhead[arrowhead]
			if !has {
				index = len(groups)
				byArrowhead[arrowhead] = index
				groups = append(groups, nil)
			}
			groups[index] = append(groups[index], root)
		}
	}
	if len(undirected) > 0 {
		// merges undirected trees to the largest one that has no arrowhead in the sentinel edge
		mergeWith := -1
		for i, group := range groups {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			if mergeWith >= 0 && len(group) <= len(groups[mergeWith]) {
				continue
			}
			// all children should have compatible edges, so we just need to check the first one
			if len(group) > 0 && !group[0].SentinelEdge.HasArrowTo(rootSentinel) {
				mergeWith = i
			}
		}
		if mergeWith < 0 {
			// if it could not fit with any of the existing trees, we need to create a new for undirected trees
			mergeWith = len(groups)
			groups = append(groups, nil)
		}
		groups[mergeWith] = append(groups[mergeWith], undirected...)
	}
	return groups, nil
}

// placementSides is the number of sides of a root on which tree placement
// puts the groups of an isolated tree.
const placementSides = 4

// StackedTreeScopes returns the scopes (nil for the root of the drawing) that
// hold an isolated tree with more placement groups than its root has sides.
// Tree placement gives each group a side of its own while one is free and
// places every further group beyond a group already on that side, so the
// further group's connections to the root detour around the nearer group.
// Scopes are returned once each, in the order of g.Nodes.
func StackedTreeScopes(ctx context.Context, g *layoutgraph.Graph) ([]*layoutgraph.Node, error) {
	if len(g.Trees) == 0 {
		return nil, nil
	}
	guard, err := newWorkGuard(ctx, "StackedTreeScopes")
	if err != nil {
		return nil, err
	}
	var scopes []*layoutgraph.Node
	seen := make(map[*layoutgraph.Node]bool)
	for _, rootSentinel := range g.Nodes {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		roots := g.Trees[rootSentinel]
		if len(roots) <= placementSides || seen[rootSentinel.Container] {
			continue
		}
		isolated, err := isIsolatedTreeGuarded(g, rootSentinel, guard)
		if err != nil {
			return nil, err
		}
		if !isolated {
			continue
		}
		groups, err := isolatedPlacementGroups(rootSentinel, roots, guard)
		if err != nil {
			return nil, err
		}
		if len(groups) > placementSides {
			seen[rootSentinel.Container] = true
			scopes = append(scopes, rootSentinel.Container)
		}
	}
	return scopes, guard.Finish()
}

// ReversingTreeScopes returns the scopes (nil for the root of the drawing) that
// hold an isolated tree with at least one branch whose sentinel edge reverses
// direction relative to its descendants. No single radial tree orientation can
// align both sides of a reversing branch in the same direction, whereas a
// layered layout can route all edges consistently.
// Scopes are returned once each, in the order of g.Nodes.
func ReversingTreeScopes(ctx context.Context, g *layoutgraph.Graph) ([]*layoutgraph.Node, error) {
	if len(g.Trees) == 0 {
		return nil, nil
	}
	guard, err := newWorkGuard(ctx, "ReversingTreeScopes")
	if err != nil {
		return nil, err
	}
	var scopes []*layoutgraph.Node
	seen := make(map[*layoutgraph.Node]bool)
	for _, rootSentinel := range g.Nodes {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		roots := g.Trees[rootSentinel]
		if len(roots) == 0 || seen[rootSentinel.Container] {
			continue
		}
		isolated, err := isIsolatedTreeGuarded(g, rootSentinel, guard)
		if err != nil {
			return nil, err
		}
		if !isolated {
			continue
		}
		for _, root := range roots {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			reverses, err := treeBranchReversesDirection(root, guard)
			if err != nil {
				return nil, err
			}
			if reverses {
				seen[rootSentinel.Container] = true
				scopes = append(scopes, rootSentinel.Container)
				break
			}
		}
	}
	return scopes, guard.Finish()
}

// dejitter performs micro-movements on nodes to remove the jittery connections that can be straightened out with slight adjustments in one direction
// E.g. jittery line:
// .             +--------->
// . +-----------+
