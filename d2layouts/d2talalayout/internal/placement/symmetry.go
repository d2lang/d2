package placement

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placementcost"
	"github.com/d2lang/d2/lib/geo"
)

// BalanceSymmetry centers simple nodes among neighbors aligned on one side.
func BalanceSymmetry(ctx context.Context, g *layoutgraph.Graph) error {
	ctx, guard, err := layoutgraph.EnsureTransactionWorkGuard(ctx, "BalanceSymmetryTransactions")
	if err != nil {
		return err
	}
	if len(g.Nodes) == 0 {
		return nil
	}
	var rollbackState *layoutgraph.GraphState
	complete := false
	defer func() {
		if !complete && rollbackState != nil {
			layoutgraph.RestoreGraphState(g, rollbackState)
		}
	}()
	// Gap normalization takes care of cases where the adjacents are on opposite ends
	// So the only case we care about is when all the adjacents are aligned on one end
	// And we just nudge to be in the middle of the alignment
	for _, n := range g.Nodes {
		if !(isSimple(g, n) || n.IsClusterVessel()) {
			continue
		}
		if n.FixedTopLeft != nil {
			continue
		}
		if len(n.Edges) < 2 {
			continue
		}
		sameSide := true
		adjacentsM := make(map[*layoutgraph.Node]struct{})
		for i := 0; i < len(n.Edges)-1; i++ {
			e1 := n.Edges[i]
			e2 := n.Edges[i+1]
			if e1.FromTableColumnIndex != nil || e1.ToTableColumnIndex != nil {
				continue
			}
			if e2.FromTableColumnIndex != nil || e2.ToTableColumnIndex != nil {
				continue
			}
			adj1 := n.Adjacent(e1)
			adj2 := n.Adjacent(e2)
			o1 := n.Orientation(adj1)
			o2 := n.Orientation(adj2)
			if !o1.SameSide(o2) {
				sameSide = false
				break
			}
			adjacentsM[adj1] = struct{}{}
			adjacentsM[adj2] = struct{}{}
		}
		if !sameSide {
			if err := balanceOppositeSideSymmetry(ctx, g, n, guard, &rollbackState); err != nil {
				return err
			}
			continue
		}
		if len(adjacentsM) < 2 {
			continue
		}
		var adjacents layoutgraph.Nodes
		for k := range adjacentsM {
			adjacents = append(adjacents, k)
		}
		// AxisScore weights smaller neighbors and can exceed one even on a
		// perfectly aligned row. A shared centerline also qualifies directly.
		if placementcost.AxisScore(adjacents) != 1 {
			if err := guard.Add(int64(len(adjacents))); err != nil {
				return err
			}
			if !shareCenterAxis(adjacents) {
				continue
			}
		}
		// Fails to look symmetrical if uneven adjacents
		if hasUnevenAreas(adjacents) {
			continue
		}
		isHorizontal := true
		if adjacents[0].Orientation(adjacents[1]).IsVertical() {
			isHorizontal = false
		}
		if n.IsClusterVessel() {
			center := adjacents.Center()
			nCenter := n.Center()
			diff := center.X - nCenter.X
			if !isHorizontal {
				diff = center.Y - nCenter.Y
			}
			// OptimizeClusters already rounds cluster centers to the nearest pixel;
			// skip sub-pixel half-pixel residuals so we do not jitter by 1px.
			if math.Abs(diff) < 1 {
				continue
			}
		}
		txn, err := g.NewRequestTransactionWithWorkGuard(ctx, guard, layoutgraph.TransactionOptions{AffectContainers: true})
		if err != nil {
			return err
		}
		if rollbackState == nil {
			rollbackState = txn.PriorGraphState
		}
		txn.AddOp(func() error {
			center := adjacents.Center()
			nCenter := n.Center()
			if isHorizontal {
				n.MoveWithChildren(math.Floor(center.X-nCenter.X), 0)
			} else {
				n.MoveWithChildren(0, math.Floor(center.Y-nCenter.Y))
			}
			if n.IsClusterVessel() {
				g.SyncClusters()
			}
			return nil
		})
		if err := txn.Commit(ctx); err != nil {
			if !layoutgraph.IsCandidateRejection(err) {
				return err
			}
		}
	}
	if err := guard.Finish(); err != nil {
		return err
	}
	complete = true
	return nil
}

func hasUnevenAreas(adjacents layoutgraph.Nodes) bool {
	maxArea := math.Inf(-1)
	for _, adj := range adjacents {
		maxArea = math.Max(maxArea, adj.Width*adj.Height)
	}
	for _, adj := range adjacents {
		if adj.Width*adj.Height < (0.5 * maxArea) {
			return true
		}
	}
	return false
}

func balanceOppositeSideSymmetry(
	ctx context.Context,
	g *layoutgraph.Graph,
	n *layoutgraph.Node,
	guard *limits.WorkGuard,
	rollbackState **layoutgraph.GraphState,
) error {
	if n.TopLeft == nil {
		return nil
	}
	seen := make(map[*layoutgraph.Node]struct{}, len(n.Edges))
	adjacents := make([]*layoutgraph.Node, 0, len(n.Edges))
	for _, e := range n.Edges {
		if e.FromTableColumnIndex != nil || e.ToTableColumnIndex != nil {
			continue
		}
		adj := n.Adjacent(e)
		if adj == nil || adj == n || adj.TopLeft == nil {
			continue
		}
		if n.IsDescendantOf(adj) || adj.IsDescendantOf(n) {
			continue
		}
		if _, exists := seen[adj]; exists {
			continue
		}
		seen[adj] = struct{}{}
		adjacents = append(adjacents, adj)
	}
	if len(adjacents) < 3 {
		return nil
	}

	var isHorizontal bool
	var sideNeg, sidePos layoutgraph.Nodes
	partition := func(horizontal bool) (layoutgraph.Nodes, layoutgraph.Nodes, bool) {
		var neg, pos layoutgraph.Nodes
		for _, adj := range adjacents {
			switch strictSideAlongFlow(n, adj, horizontal) {
			case -1:
				neg = append(neg, adj)
			case 1:
				pos = append(pos, adj)
			default:
				return nil, nil, false
			}
		}
		return neg, pos, len(neg) >= 1 && len(pos) >= 1 && (len(neg) >= 2 || len(pos) >= 2)
	}
	if neg, pos, ok := partition(true); ok {
		isHorizontal, sideNeg, sidePos = true, neg, pos
	} else if neg, pos, ok := partition(false); ok {
		isHorizontal, sideNeg, sidePos = false, neg, pos
	} else {
		return nil
	}

	nCenter := axisCenterCoord(n, isHorizontal)
	deltaNeg := centerAlignDelta(nCenter, groupAxisCenter(sideNeg, isHorizontal))
	deltaPos := centerAlignDelta(nCenter, groupAxisCenter(sidePos, isHorizontal))
	if deltaNeg == 0 && deltaPos == 0 {
		return nil
	}

	negSet := make(map[*layoutgraph.Node]struct{}, len(sideNeg))
	for _, s := range sideNeg {
		negSet[s] = struct{}{}
	}
	posSet := make(map[*layoutgraph.Node]struct{}, len(sidePos))
	for _, s := range sidePos {
		posSet[s] = struct{}{}
	}

	for _, entry := range []struct {
		side layoutgraph.Nodes
		set  map[*layoutgraph.Node]struct{}
	}{
		{sideNeg, negSet},
		{sidePos, posSet},
	} {
		side := entry.side
		if len(side) < 2 {
			continue
		}
		if placementcost.AxisScore(side) != 1 {
			if err := guard.Add(int64(len(side))); err != nil {
				return err
			}
			if !shareCenterAxis(side) {
				return nil
			}
		}
		if hasUnevenAreas(side) {
			return nil
		}
		if isHorizontal && side[0].Orientation(side[1]).IsVertical() {
			return nil
		}
		if !isHorizontal && side[0].Orientation(side[1]).IsHorizontal() {
			return nil
		}
		// Connected peers (e.g., a K3 triangle or retry loop) are not an open
		// sibling fan; shifting the pair breaks straight orthogonal legs.
		if anyPeersShareEdge(side, entry.set) {
			return nil
		}
	}

	excluded := []*layoutgraph.Node{n}
	compNeg, negOK := movableSideComponent(g, sideNeg, excluded, posSet)
	compPos, posOK := movableSideComponent(g, sidePos, excluded, negSet)
	if !negOK && !posOK {
		return nil
	}
	if negOK && posOK {
		// Verify disjointness across both sides.
		negCompSet := make(map[*layoutgraph.Node]struct{}, len(compNeg))
		for _, u := range compNeg {
			negCompSet[u] = struct{}{}
		}
		for _, u := range compPos {
			if _, shared := negCompSet[u]; shared {
				return nil
			}
		}
	}

	beforeLenComputed := false
	var beforeLen float64
	tryShift := func(move func()) (bool, error) {
		if !beforeLenComputed {
			var err error
			beforeLen, err = placementcost.EdgeLength(ctx, g, placementcost.EdgeLengthOptions{IncludeNodeSizes: true, EnforceMinimumGap: false, PenalizeDirection: true})
			if err != nil {
				return false, err
			}
			beforeLenComputed = true
		}
		txn, err := g.NewRequestTransactionWithWorkGuard(ctx, guard, layoutgraph.TransactionOptions{AffectContainers: true})
		if err != nil {
			return false, err
		}
		if *rollbackState == nil {
			*rollbackState = txn.PriorGraphState
		}
		txn.AddOp(func() error {
			move()
			g.SyncClusters()
			g.SyncSequences()
			return nil
		})
		if err := txn.Commit(ctx); err != nil {
			if !layoutgraph.IsCandidateRejection(err) {
				return false, err
			}
			return false, nil
		}
		afterLen, err := placementcost.EdgeLength(ctx, g, placementcost.EdgeLengthOptions{IncludeNodeSizes: true, EnforceMinimumGap: false, PenalizeDirection: true})
		if err != nil {
			txn.Rollback()
			return false, err
		}
		if geo.PrecisionCompare(afterLen, beforeLen, geo.PRECISION) > 0 {
			txn.Rollback()
			return false, nil
		}
		return true, nil
	}

	if negOK && posOK {
		if applied, err := tryShift(func() {
			translateNodesAlongAxis(compNeg, deltaNeg, isHorizontal)
			translateNodesAlongAxis(compPos, deltaPos, isHorizontal)
		}); err != nil || applied {
			return err
		}
	}
	if negOK {
		targetDelta := centerAlignDelta(groupAxisCenter(sidePos, isHorizontal), nCenter)
		if targetDelta != 0 {
			if applied, err := tryShift(func() {
				translateNodesAlongAxis(compNeg, deltaNeg+targetDelta, isHorizontal)
				if isHorizontal {
					n.MoveWithChildren(targetDelta, 0)
				} else {
					n.MoveWithChildren(0, targetDelta)
				}
			}); err != nil || applied {
				return err
			}
		}
	}
	if posOK {
		targetDelta := centerAlignDelta(groupAxisCenter(sideNeg, isHorizontal), nCenter)
		if targetDelta != 0 {
			if _, err := tryShift(func() {
				translateNodesAlongAxis(compPos, deltaPos+targetDelta, isHorizontal)
				if isHorizontal {
					n.MoveWithChildren(targetDelta, 0)
				} else {
					n.MoveWithChildren(0, targetDelta)
				}
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func shareCenterAxis(nodes layoutgraph.Nodes) bool {
	first := nodes[0].Center()
	sameX, sameY := true, true
	for _, node := range nodes[1:] {
		center := node.Center()
		sameX = sameX && center.X == first.X
		sameY = sameY && center.Y == first.Y
	}
	// Coincident centers do not identify a row or a column.
	return sameX != sameY
}

// isSimple reports whether node participates only as a regular placement node,
// rather than as or inside one of the engine's structured graph forms.
func isSimple(graph *layoutgraph.Graph, node *layoutgraph.Node) bool {
	return !(node.IsContainer() || graph.IsTreeSentinel(node) || node.IsClusterVessel() || graph.IsSequenceVessel(node) || node.Cluster != nil || node.Hierarchy != nil)
}
