package placement

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placementcost"
	"github.com/d2lang/d2/lib/geo"
)

const (
	// maxEquidistanceGap caps the equalized half-gap at which equidistance may
	// pull a node a large distance away from a nearby neighbor.
	maxEquidistanceGap = 2.5 * placementcost.IdealGapSize
	// maxEquidistanceShift permits modest centering nudges between neighbors
	// that are already widely separated, while preventing large displacements
	// that strand a close neighbor across an empty span.
	maxEquidistanceShift = placementcost.IdealGapSize
)

// Equidistance centers nodes between aligned neighbors.
//
// A ---------------- B ------ C
// Move B to the midpoint of A and C.
func Equidistance(ctx context.Context, g *layoutgraph.Graph) (bool, error) {
	ctx, _, err := layoutgraph.EnsureTransactionWorkGuard(ctx, "EquidistanceTransactions")
	if err != nil {
		return false, err
	}
	if err := layoutgraph.Validate(ctx, "Equidistance", g); err != nil {
		return false, err
	}
	originalPositions, err := snapshotNodePositionsContext(ctx, "Equidistance", g.Nodes)
	if err != nil {
		return false, err
	}
	complete := false
	defer func() {
		if !complete {
			restoreNodePositions(originalPositions)
		}
	}()
	reachabilityGuard, err := limits.NewWorkGuard(ctx, "EquidistanceReachability", limits.MaxEngineWorkUnits)
	if err != nil {
		return false, err
	}
	// Only positions change while nodes are tried (transactions move nodes
	// and re-wrap containers, rollbacks restore them), so the session
	// re-evaluates only the terms a move can change; its results are those of
	// placementcost.EdgeLength.
	scores := placementcost.NewEdgeLengthSession(g, placementcost.EdgeLengthOptions{EdgeAbductions: nil, IncludeNodeSizes: true, EnforceMinimumGap: false, PenalizeDirection: true})
	defer scores.Close()
	movedHorizontally := false
	movedVertically := false
	for _, n := range g.Nodes {
		movedHorizontally2, err := equidistanceNodeGuarded(ctx, n, g, true, reachabilityGuard, scores)
		if err != nil {
			return false, err
		}
		movedVertically2, err := equidistanceNodeGuarded(ctx, n, g, false, reachabilityGuard, scores)
		if err != nil {
			return false, err
		}
		if movedHorizontally2 {
			movedHorizontally = true
		}
		if movedVertically2 {
			movedVertically = true
		}
	}
	// Try multiple times, because moving one may result in different symmetries for others
	if movedHorizontally {
		movedAgain := false
		for i := 0; i < 5; i++ {
			for _, n := range g.Nodes {
				m, err := equidistanceNodeGuarded(ctx, n, g, true, reachabilityGuard, scores)
				if err != nil {
					return false, err
				}
				if m {
					movedAgain = true
				}
			}
			if !movedAgain {
				break
			}
			movedAgain = false
		}
	}
	if movedVertically {
		movedAgain := false
		for i := 0; i < 5; i++ {
			for _, n := range g.Nodes {
				m, err := equidistanceNodeGuarded(ctx, n, g, false, reachabilityGuard, scores)
				if err != nil {
					return false, err
				}
				if m {
					movedAgain = true
				}
			}
			if !movedAgain {
				break
			}
			movedAgain = false
		}
	}

	if err := reachabilityGuard.Finish(); err != nil {
		return false, err
	}
	complete = true
	return movedHorizontally || movedVertically, nil
}

func equidistanceNodeGuarded(ctx context.Context, n *layoutgraph.Node, g *layoutgraph.Graph, isHorizontal bool, reachabilityGuard *limits.WorkGuard, scores *placementcost.EdgeLengthSession) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if n.Hierarchy != nil {
		return false, nil
	}
	if _, has := g.NodeToTree[n]; has {
		return false, nil
	}
	if g.IsTreeSentinel(n) {
		return false, nil
	}
	if n.FixedTopLeft != nil {
		return false, nil
	}

	var nearestBack *layoutgraph.Node
	var nearestFront *layoutgraph.Node

	for _, e := range n.Edges {
		adj := n.Adjacent(e)
		if n.IsDescendantOf(adj) || adj.IsDescendantOf(n) {
			return false, nil
		}
		if isHorizontal {
			// Left
			if adj.TopLeft.X+adj.Width < n.TopLeft.X {
				if nearestBack == nil || adj.TopLeft.X+adj.Width > nearestBack.TopLeft.X+nearestBack.Width {
					nearestBack = adj
				}
			}
			// Right
			if adj.TopLeft.X > n.TopLeft.X+n.Width {
				if nearestFront == nil || adj.TopLeft.X < nearestFront.TopLeft.X {
					nearestFront = adj
				}
			}
		} else {
			// Top
			if adj.TopLeft.Y+adj.Height < n.TopLeft.Y {
				if nearestBack == nil || adj.TopLeft.Y+adj.Height > nearestBack.TopLeft.Y+nearestBack.Height {
					nearestBack = adj
				}
			}
			// Bottom
			if adj.TopLeft.Y > n.TopLeft.Y+n.Height {
				if nearestFront == nil || adj.TopLeft.Y < nearestFront.TopLeft.Y {
					nearestFront = adj
				}
			}
		}
	}

	if nearestBack == nil || nearestFront == nil {
		return false, nil
	}

	var otherConnected []*layoutgraph.Node
	seenConnected := make(map[*layoutgraph.Node]struct{})
	for _, e := range n.Edges {
		adj := n.Adjacent(e)
		if adj == nearestBack || adj == nearestFront {
			continue
		}
		if isHorizontal {
			if !adj.Orientation(n).IsVertical() {
				continue
			}
		} else {
			if !adj.Orientation(n).IsHorizontal() {
				continue
			}
		}
		if adj.IsDescendantOf(nearestBack) || nearestBack.IsDescendantOf(adj) {
			continue
		}
		if adj.IsDescendantOf(nearestFront) || nearestFront.IsDescendantOf(adj) {
			continue
		}

		reachable, err := adj.AllReachableNodesContext(false, true, true, map[*layoutgraph.Node]struct{}{
			n:            {},
			nearestBack:  {},
			nearestFront: {},
		}, reachabilityGuard)
		if err != nil {
			return false, err
		}

		for _, reachableN := range reachable {
			if err := reachabilityGuard.Step(); err != nil {
				return false, err
			}
			if _, seen := seenConnected[reachableN]; seen {
				continue
			}
			seenConnected[reachableN] = struct{}{}
			otherConnected = append(otherConnected, reachableN)
		}
	}

	ancestorBack := n.NearestSharedAncestor(nearestBack)
	ancestorFront := n.NearestSharedAncestor(nearestFront)

	/*

			We want to be able to move the whole container
		 ┌────┐           ┌─────────┐        ┌──────┐
		 │    │           │         │        │      │
		 │    │           │  ┌───┐  │        │      │
		 │    │           │  └───┘  │        │      │
		 └────┘           │         │        │      │
		                  └─────────┘        └──────┘

	*/
	for n.OwningContainer() != nil && !nearestBack.IsDescendantOf(n.OwningContainer()) && !nearestFront.IsDescendantOf(n.OwningContainer()) {
		n = n.OwningContainer()
	}
	if n.FixedTopLeft != nil {
		return false, nil
	}

	/*

			If b is the nearest back in !isHorizontal, b's container is relevant and should be used.

						┌─────┐
						│     │
						│  a  │
						└─────┘



			┌────────────────┐
			│                │
			│                │
			│                │
			│     ┌────┐     │
			│     │ b  │     │
			│     │    │     │
			│     └────┘     │
			│                │
			│                │
			│                │
			└────────────────┘

			But if it's like this, we don't care


		                      ┌──────┐
		                      │      │
		┌────────────────┐    │  a   │
		│                │    │      │
		│                │    └──────┘
		│                │
		│     ┌────┐     │
		│     │ b  │     │
		│     │    │     │
		│     └────┘     │
		│                │
		│                │
		│                │
		└────────────────┘
	*/
	for nearestBack.OwningContainer() != ancestorBack {
		container := nearestBack.OwningContainer()
		if isHorizontal {
			if container.TopLeft.X+container.Width < n.TopLeft.X {
				nearestBack = nearestBack.OwningContainer()
			} else {
				break
			}
		} else {
			if container.TopLeft.Y+container.Height < n.TopLeft.Y {
				nearestBack = nearestBack.OwningContainer()
			} else {
				break
			}
		}
	}
	for nearestFront.OwningContainer() != ancestorFront {
		container := nearestFront.OwningContainer()
		if isHorizontal {
			if container.TopLeft.X > n.TopLeft.X+n.Width {
				nearestFront = nearestFront.OwningContainer()
			} else {
				break
			}
		} else {
			if container.TopLeft.Y > n.TopLeft.Y+n.Height {
				nearestFront = nearestFront.OwningContainer()
			} else {
				break
			}
		}
	}

	// Filter connected nodes after n, nearestBack, and nearestFront have finished
	// container promotion so we never translate an anchor, a descendant of a
	// promoted anchor, an ancestor/descendant of n, or a nested descendant twice.
	otherConnected, err := filterEquidistanceConnected(g, n, nearestBack, nearestFront, otherConnected, reachabilityGuard)
	if err != nil {
		return false, err
	}

	diffX := 0.
	diffY := 0.
	var halfGap, shift float64
	if isHorizontal {
		x := math.Round((nearestBack.TopLeft.X+nearestBack.Width+nearestFront.TopLeft.X)/2. - n.Width/2.)
		diffX = x - n.TopLeft.X
		halfGap = (nearestFront.TopLeft.X - (nearestBack.TopLeft.X + nearestBack.Width) - n.Width) / 2.
		shift = math.Abs(diffX)
	} else {
		y := math.Round((nearestBack.TopLeft.Y+nearestBack.Height+nearestFront.TopLeft.Y)/2. - n.Height/2.)
		diffY = y - n.TopLeft.Y
		halfGap = (nearestFront.TopLeft.Y - (nearestBack.TopLeft.Y + nearestBack.Height) - n.Height) / 2.
		shift = math.Abs(diffY)
	}

	if diffX == 0 && diffY == 0 {
		return false, ctx.Err()
	}
	if halfGap > maxEquidistanceGap && shift > maxEquidistanceShift {
		return false, ctx.Err()
	}
	originalLength, err := scores.EdgeLengthBase(ctx)
	if err != nil {
		return false, err
	}
	txn, err := g.NewRequestTransaction(ctx, layoutgraph.TransactionOptions{AffectContainers: true})
	if err != nil {
		return false, err
	}
	defer txn.Release()

	rolledBack := false
	var soloMoveLength float64
	var connectedMoveLength float64

	// First try moving just the node by itself
	txn.AddOp(func() error {
		n.MoveWithChildren(diffX, diffY)
		return nil
	})
	if err := txn.Commit(ctx); err != nil {
		if !layoutgraph.IsCandidateRejection(err) {
			return false, err
		}
		rolledBack = true
	}
	if !rolledBack {
		newLength, err := scores.EdgeLength(ctx)
		if err != nil {
			txn.Rollback()
			return false, err
		}
		if geo.PrecisionCompare(newLength, originalLength, geo.PRECISION) <= 0 {
			soloMoveLength = newLength
		}
		txn.Rollback()
	}

	txn.Clear()

	// Then try moving with connected
	if len(otherConnected) > 0 {
		rolledBack = false
		txn.AddOp(func() error {
			for _, n2 := range append(otherConnected, n) {
				n2.MoveWithChildren(diffX, diffY)
			}
			return nil
		})
		if err := txn.Commit(ctx); err != nil {
			if !layoutgraph.IsCandidateRejection(err) {
				return false, err
			}
			rolledBack = true
		}
		if !rolledBack {
			newLength, err := scores.EdgeLength(ctx)
			if err != nil {
				txn.Rollback()
				return false, err
			}
			if geo.PrecisionCompare(newLength, originalLength, geo.PRECISION) <= 0 {
				connectedMoveLength = newLength
			}
			txn.Rollback()
		}
	}

	txn.Clear()

	// Then use the best global edge length and move it there
	if soloMoveLength == 0 && connectedMoveLength == 0 {
		return false, nil
	} else {
		txn.AddOp(func() error {
			if soloMoveLength == 0 && connectedMoveLength > 0 {
				for _, n2 := range append(otherConnected, n) {
					n2.MoveWithChildren(diffX, diffY)
				}
			} else if soloMoveLength > 0 && connectedMoveLength == 0 {
				n.MoveWithChildren(diffX, diffY)
			} else if geo.PrecisionCompare(soloMoveLength, connectedMoveLength, geo.PRECISION) < 0 {
				n.MoveWithChildren(diffX, diffY)
			} else {
				for _, n2 := range append(otherConnected, n) {
					n2.MoveWithChildren(diffX, diffY)
				}
			}

			return nil
		})

		if err := txn.Commit(ctx); err != nil {
			return false, err
		}
	}
	return true, nil
}

func equidistanceParent(node *layoutgraph.Node) *layoutgraph.Node {
	if node == nil {
		return nil
	}
	if node.Container != nil {
		return node.Container
	}
	if node.Cluster != nil {
		return node.Cluster.Vessel
	}
	if node.Sequence != nil {
		return node.Sequence.Vessel
	}
	return nil
}

func filterEquidistanceConnected(
	g *layoutgraph.Graph,
	n, nearestBack, nearestFront *layoutgraph.Node,
	candidates []*layoutgraph.Node,
	guard *limits.WorkGuard,
) ([]*layoutgraph.Node, error) {
	if len(candidates) == 0 {
		return nil, nil
	}
	surviving := make([]*layoutgraph.Node, 0, len(candidates))
	keptSet := make(map[*layoutgraph.Node]struct{}, len(candidates))
	for _, c := range candidates {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		if n.IsDescendantOf(c) || c.IsDescendantOf(n) {
			continue
		}
		if c.IsDescendantOf(nearestBack) || nearestBack.IsDescendantOf(c) {
			continue
		}
		if c.IsDescendantOf(nearestFront) || nearestFront.IsDescendantOf(c) {
			continue
		}
		surviving = append(surviving, c)
		keptSet[c] = struct{}{}
	}
	if len(surviving) == 0 {
		return nil, nil
	}

	// Check fixed constraints across all surviving nodes (before dropping covered
	// descendants) and descendants of kept containers/vessels, while removing any
	// node whose ancestor is also in keptSet so MoveWithChildren never translates
	// a descendant twice.
	deduped := make([]*layoutgraph.Node, 0, len(surviving))
	for _, c := range surviving {
		if c.FixedTopLeft != nil {
			return nil, nil
		}
		covered := false
		for anc, depth := equidistanceParent(c), 0; anc != nil && depth < layoutgraph.MaxTopologyDepth; anc, depth = equidistanceParent(anc), depth+1 {
			if err := guard.Step(); err != nil {
				return nil, err
			}
			if _, in := keptSet[anc]; in {
				covered = true
				break
			}
		}
		if !covered {
			deduped = append(deduped, c)
		}
	}

	// Reject the connected group if any kept node owns a fixed descendant that
	// MoveWithChildren would translate (containers, clusters, or sequences).
	for _, root := range deduped {
		queue := []*layoutgraph.Node{root}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			for _, child := range g.Containers[cur] {
				if err := guard.Step(); err != nil {
					return nil, err
				}
				if child.FixedTopLeft != nil {
					return nil, nil
				}
				queue = append(queue, child)
			}
			if cur.IsClusterVessel() {
				if cl := g.Clusters[cur]; cl != nil {
					for _, child := range cl.Nodes {
						if err := guard.Step(); err != nil {
							return nil, err
						}
						if child.FixedTopLeft != nil {
							return nil, nil
						}
						queue = append(queue, child)
					}
				}
			}
			if seq := g.Sequences[cur]; seq != nil {
				for _, child := range seq.Nodes {
					if err := guard.Step(); err != nil {
						return nil, err
					}
					if child.FixedTopLeft != nil {
						return nil, nil
					}
					queue = append(queue, child)
				}
			}
		}
	}
	return deduped, nil
}
