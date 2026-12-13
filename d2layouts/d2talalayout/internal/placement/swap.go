package placement

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placementcost"
	"github.com/d2lang/d2/lib/geo"
)

type swapPositions struct {
	a, b geo.Point
}

func (p swapPositions) apply(a, b *layoutgraph.Node) {
	a.MoveAbsWithChildren(p.a.X, p.a.Y)
	b.MoveAbsWithChildren(p.b.X, p.b.Y)
}

// Try exchanging the top-left corners first, then align the outer edges
// on the axes separating the siblings. Both variants are symmetric in a
// and b. Compare the actual targets, since equal sizes alone do not imply
// equal positions after rounding.
func swapVariants(a, b *layoutgraph.Node) [2]swapPositions {
	plain := swapPositions{*b.TopLeft, *a.TopLeft}
	smart := swapPositions{*a.TopLeft, *b.TopLeft}
	o := a.Orientation(b)
	switch o {
	case geo.Left, geo.TopLeft, geo.BottomLeft:
		smart.a.X = b.TopLeft.X + b.Width - a.Width
		smart.b.X = a.TopLeft.X
	case geo.Right, geo.TopRight, geo.BottomRight:
		smart.a.X = b.TopLeft.X
		smart.b.X = a.TopLeft.X + a.Width - b.Width
	}
	switch o {
	case geo.Top, geo.TopLeft, geo.TopRight:
		smart.a.Y = b.TopLeft.Y + b.Height - a.Height
		smart.b.Y = a.TopLeft.Y
	case geo.Bottom, geo.BottomLeft, geo.BottomRight:
		smart.a.Y = b.TopLeft.Y
		smart.b.Y = a.TopLeft.Y + a.Height - b.Height
	}
	return [2]swapPositions{plain, smart}
}

// swapNeighbourhood is how many of a node's siblings swapOptimize tries: the
// ones whose centres are nearest to the node's centre.
const swapNeighbourhood = 6

// nearestSwapCandidates returns the at most k siblings of node that can be
// swapped with it (placed, not node, not in a tree, not in a hierarchy, not
// fixed) whose centres are nearest to node's centre (squared distance, ties
// in sibling order), in sibling order. With at most k such siblings it
// returns them all. out is reused storage.
func nearestSwapCandidates(g *layoutgraph.Graph, node *layoutgraph.Node, siblings []*layoutgraph.Node, k int, out []*layoutgraph.Node) []*layoutgraph.Node {
	out = out[:0]
	if node.TopLeft == nil || k <= 0 {
		return out
	}
	type candidate struct {
		index    int
		distance float64
	}
	var nearest [swapNeighbourhood]candidate
	k = min(k, len(nearest))
	found := 0
	cx, cy := node.TopLeft.X+node.Width/2, node.TopLeft.Y+node.Height/2
	for i, sibling := range siblings {
		if sibling == node || sibling == nil || sibling.TopLeft == nil || sibling.Hierarchy != nil || sibling.FixedTopLeft != nil {
			continue
		}
		if _, has := g.NodeToTree[sibling]; has {
			continue
		}
		dx := sibling.TopLeft.X + sibling.Width/2 - cx
		dy := sibling.TopLeft.Y + sibling.Height/2 - cy
		c := candidate{index: i, distance: dx*dx + dy*dy}
		if math.IsNaN(c.distance) {
			c.distance = math.Inf(1)
		}
		// Insert into the sorted list of the nearest; a later sibling at an
		// equal distance goes after the earlier ones.
		j := found
		if found < k {
			found++
		} else if !(c.distance < nearest[k-1].distance) {
			continue
		} else {
			j = k - 1
		}
		for j > 0 && c.distance < nearest[j-1].distance {
			nearest[j] = nearest[j-1]
			j--
		}
		nearest[j] = c
	}
	chosen := nearest[:found]
	// Back to sibling order.
	for i := 1; i < len(chosen); i++ {
		for j := i; j > 0 && chosen[j].index < chosen[j-1].index; j-- {
			chosen[j], chosen[j-1] = chosen[j-1], chosen[j]
		}
	}
	for _, c := range chosen {
		out = append(out, siblings[c.index])
	}
	return out
}

// isSymmetricFlowSwap reports whether swapping a and b would merely reflect a
// symmetric 2-node pair or 3-node path endpoints (e.g. A -> B -> C swapping A
// and C across B), which cannot reduce crossings or external edge length and
// can flip a clean forward flow backwards due to unequal node dimensions.
func isSymmetricFlowSwap(g *layoutgraph.Graph, a, b *layoutgraph.Node) bool {
	if isIsolatedSwapPair(g, a, b) {
		return true
	}
	// Check 3-node directed path endpoints A -> B -> C (degree-1 leaves sharing
	// a degree-2 non-container midpoint B, with one directed edge entering B and
	// one leaving B).
	if !a.IsContainer() && !b.IsContainer() && len(a.Edges) == 1 && len(b.Edges) == 1 && len(a.Nears) == 0 && len(b.Nears) == 0 {
		ea, eb := a.Edges[0], b.Edges[0]
		if ea.HasNestedAnchor() || eb.HasNestedAnchor() {
			return false
		}
		midA, midB := a.Adjacent(ea), b.Adjacent(eb)
		if midA == midB && midA != nil && midA != a && midA != b && !midA.IsContainer() && len(midA.Edges) == 2 {
			fromA, toA, dirA := ea.DirectedEndpoints()
			fromB, toB, dirB := eb.DirectedEndpoints()
			if dirA && dirB && ((fromA == a && toA == midA && fromB == midB && toB == b) ||
				(fromB == b && toB == midB && fromA == midA && toA == a)) {
				return true
			}
		}
	}
	return false
}

// isIsolatedSwapPair reports whether a and b (including their nested container
// descendants) only have edges connecting each other. Swapping an isolated
// 2-node pair is topologically a reflection that cannot reduce crossings or
// external edge lengths, and can spuriously reverse a clean forward flow when
// the two boxes have different heights or widths.
func isIsolatedSwapPair(g *layoutgraph.Graph, a, b *layoutgraph.Node) bool {
	if a == nil || b == nil || a == b {
		return false
	}
	// Fast zero-allocation path for plain leaf pairs.
	if !a.IsContainer() && !b.IsContainer() {
		if len(a.Edges) == 0 || len(b.Edges) == 0 {
			return false
		}
		hasBetween := false
		for _, e := range a.Edges {
			if e.HasNestedAnchor() {
				return false
			}
			adj := a.Adjacent(e)
			if adj == a {
				continue
			}
			if adj == b {
				hasBetween = true
				continue
			}
			return false
		}
		if !hasBetween {
			return false
		}
		for _, e := range b.Edges {
			if e.HasNestedAnchor() {
				return false
			}
			adj := b.Adjacent(e)
			if adj == b || adj == a {
				continue
			}
			return false
		}
		return true
	}
	inA := make(map[*layoutgraph.Node]struct{}, 4)
	inB := make(map[*layoutgraph.Node]struct{}, 4)
	inA[a] = struct{}{}
	for _, d := range g.AllDescendantNodes(a, true) {
		inA[d] = struct{}{}
	}
	if _, nested := inA[b]; nested {
		return false
	}
	inB[b] = struct{}{}
	for _, d := range g.AllDescendantNodes(b, true) {
		inB[d] = struct{}{}
	}
	if _, nested := inB[a]; nested {
		return false
	}
	hasBetween := false
	check := func(own, other map[*layoutgraph.Node]struct{}) bool {
		for n := range own {
			for _, e := range n.Edges {
				if e.HasNestedAnchor() {
					return false
				}
				adj := n.Adjacent(e)
				if _, ok := own[adj]; ok {
					continue
				}
				if _, ok := other[adj]; ok {
					hasBetween = true
					continue
				}
				return false
			}
		}
		return true
	}
	return check(inA, inB) && check(inB, inA) && hasBetween
}

// swapOptimize swaps node positions when doing so lowers placement cost.
func swapOptimize(ctx context.Context, nodes layoutgraph.Nodes, g *layoutgraph.Graph) (bool, error) {
	ctx, guard, err := layoutgraph.EnsureTransactionWorkGuard(ctx, "SwapOptimizeTransactions")
	if err != nil {
		return false, err
	}
	symmetryCost := g.CellSize
	swapMade := false

	measure := func(n *layoutgraph.Node) (float64, error) {
		l, err := placementcost.NodeEdgeLength(ctx, n, placementcost.EdgeLengthOptions{EdgeAbductions: nil, IncludeNodeSizes: true, EnforceMinimumGap: false, PenalizeDirection: true})
		if err != nil {
			return 0, err
		}
		columnCrossingCost, err := placementcost.ColumnCrossingCost(ctx, n, nil)
		if err != nil {
			return 0, err
		}
		symmetry, err := placementcost.NodeSymmetry(ctx, n, nil)
		if err != nil {
			return 0, err
		}
		l += columnCrossingCost
		l -= symmetry * symmetryCost * float64(len(n.Edges))
		return l, nil
	}

	txn, err := g.NewRequestTransaction(ctx, layoutgraph.TransactionOptions{AffectContainers: true, StableStructure: true})
	if err != nil {
		return false, err
	}
	defer txn.Release()
	// Commit runs the same operation for each trial. Rollback and
	// UpdateState restore or advance the snapshot, keeping the operation.
	var first, second *layoutgraph.Node
	var targets swapPositions
	txn.AddOp(func() error {
		targets.apply(first, second)
		return nil
	})

	// Only positions change while the swaps are tried (transactions move
	// nodes and re-wrap containers, rollbacks restore them), so the session
	// re-evaluates only the terms a trial can change. Its results are those
	// of placementcost.EdgeLength and GraphEdgeCrossings.
	scores := placementcost.NewEdgeLengthSession(g, placementcost.EdgeLengthOptions{EdgeAbductions: nil, IncludeNodeSizes: true, EnforceMinimumGap: false, PenalizeDirection: true})
	defer scores.Close()
	// Until a swap is committed, each sibling pair leads to the same
	// two trial geometries in either order. Remember the work charged for
	// pairs ruled out by validation or the global criteria alone. A local
	// veto by one endpoint says nothing about the other.
	type pair [2]*layoutgraph.Node
	rejected := make(map[pair]int64)
	var candidates []*layoutgraph.Node
	for _, node := range nodes {
		if _, has := g.NodeToTree[node]; has {
			continue
		}
		if node.Hierarchy != nil {
			continue
		}
		if node.FixedTopLeft != nil {
			continue
		}
		if len(node.Edges) == 0 && !node.HasLeakyEdge() {
			continue
		}

		currentGlobalL, err := scores.EdgeLengthBase(ctx)
		if err != nil {
			return false, err
		}
		hasDirectEdges := false
		for _, e := range node.Edges {
			if e != nil && !e.IsInvisible && !e.IsLoop() {
				hasDirectEdges = true
				break
			}
		}
		var currentL1 float64
		if hasDirectEdges {
			currentL1, err = measure(node)
			if err != nil {
				return false, err
			}
		}
		currentCrossings, err := scores.GraphEdgeCrossings(ctx)
		if err != nil {
			return false, err
		}

		var best swapPositions
		var bestSwapCandidate *layoutgraph.Node
		bestSwapEdgeLength := currentGlobalL
		costs := g.RoutingCosts()
		reuse := ctx.Done() != nil && costs.Turn > 0 && costs.Crossing > 0

		// Only the nearest siblings are tried: a swap with a distant node
		// rarely shortens the edges, and each trial validates the graph twice.
		candidates = nearestSwapCandidates(g, node, g.Containers[node.Container], swapNeighbourhood, candidates)
		for _, swapCandidate := range candidates {
			if swapCandidate == node {
				continue
			}
			if _, has := g.NodeToTree[swapCandidate]; has {
				continue
			}
			if swapCandidate.Hierarchy != nil {
				continue
			}
			if swapCandidate.FixedTopLeft != nil {
				continue
			}
			if g.Direction(node.Container) == geo.NONE && isSymmetricFlowSwap(g, node, swapCandidate) {
				continue
			}

			if work, seen := rejected[pair{swapCandidate, node}]; seen {
				if err := guard.Add(work); err != nil {
					return false, err
				}
				continue
			}

			start := guard.Used()
			variants := swapVariants(node, swapCandidate)
			rejectedGlobally := true
			for i, positions := range variants {
				if reuse && i == 1 && positions == variants[0] {
					// This is the same trial, including the local veto. The
					// first variant wins ties. Keep its second work charge.
					if err := guard.Add(guard.Used() - start); err != nil {
						return false, err
					}
					break
				}
				first, second, targets = node, swapCandidate, positions
				err = txn.Commit(ctx)
				if err != nil {
					if layoutgraph.IsCandidateRejection(err) {
						continue
					}
					return false, err
				}
				var localL, globalL float64
				var crossings int64
				if reuse {
					// Extra crossings always veto the swap. Only a tie
					// can require the endpoint's score, and then only
					// if this variant could improve the current choice.
					crossings, err = scores.GraphEdgeCrossings(ctx)
					if err == nil && crossings <= currentCrossings {
						globalL, err = scores.EdgeLength(ctx)
						if err == nil && crossings == currentCrossings && hasDirectEdges &&
							geo.PrecisionCompare(globalL, bestSwapEdgeLength, geo.PRECISION) < 0 {
							localL, err = measure(node)
						}
					}
				} else {
					// Preserve both lazy cost initialization and observable
					// polling order for contexts without a Done channel.
					if hasDirectEdges {
						localL, err = measure(node)
					}
					if err == nil {
						globalL, err = scores.EdgeLength(ctx)
					}
					if err == nil {
						crossings, err = scores.GraphEdgeCrossings(ctx)
					}
				}
				txn.Rollback()
				if err != nil {
					return false, err
				}

				if math.IsNaN(globalL) || crossings > currentCrossings || geo.PrecisionCompare(globalL, currentGlobalL, geo.PRECISION) >= 0 {
					continue
				}
				rejectedGlobally = false
				if bestSwapCandidate != nil && geo.PrecisionCompare(globalL, bestSwapEdgeLength, geo.PRECISION) >= 0 {
					continue
				}
				// Reducing crossings bypasses the local veto.
				if crossings == currentCrossings && hasDirectEdges && geo.PrecisionCompare(localL, currentL1, geo.PRECISION) >= 0 {
					continue
				}
				bestSwapCandidate = swapCandidate
				best = positions
				bestSwapEdgeLength = globalL
			}
			if reuse && rejectedGlobally && node.Cluster == nil && swapCandidate.Cluster == nil && node.Sequence == nil && swapCandidate.Sequence == nil {
				rejected[pair{node, swapCandidate}] = guard.Used() - start
			}
		}

		if bestSwapCandidate != nil {
			clear(rejected)
			swapMade = true
			first, second, targets = node, bestSwapCandidate, best
			err := txn.Commit(ctx)
			if err != nil {
				return false, err
			}
			if err := txn.UpdateState(); err != nil {
				return false, err
			}
		}
	}

	return swapMade, nil
}
