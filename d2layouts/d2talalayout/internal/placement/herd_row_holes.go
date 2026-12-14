package placement

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/placementcost"
	"github.com/d2lang/d2/internal/xsort"
	"github.com/d2lang/d2/lib/geo"
)

// CloseHerdRowHoles closes, in a herd-row trial, the holes that axis
// alignment leaves in lined-up herd rows. Placement settles the children of
// two facing containers each into an evenly spaced row, but each in its own
// order. Alignment then moves single members onto their partners' lines,
// which merges the two orders into one and can leave, in both rows, a gap a
// member would fit in. Each such gap is narrowed to the row's usual gap by
// moving everything past it back along the row, in every container that a
// connection lined up across the row ties to it, when the move overlaps
// nothing and adds no length to the connections.
func CloseHerdRowHoles(ctx context.Context, g *layoutgraph.Graph) error {
	if !herdRows(ctx) {
		// A hole on any intermediate alignment matters, even if later
		// passes fill it. An inconclusive scan keeps the full trial.
		probe, _ := ctx.Value(herdRowsProbeKey{}).(*HerdRowsProbe)
		if probe != nil && probe.Staggered && !probe.CanClose {
			guard, err := limits.NewOptimizationWorkGuard(ctx, "HerdRowHoles", limits.MaxOptimizationWorkUnits)
			if err == nil {
				for _, container := range g.Nodes {
					holes, err := herdRowHoles(g, container, guard)
					if err != nil || len(holes) != 0 {
						probe.CanClose = true
						break
					}
				}
			} else {
				probe.CanClose = true
			}
		}
		return nil
	}
	ctx, _, err := layoutgraph.EnsureTransactionWorkGuard(ctx, "CloseHerdRowHolesTransactions")
	if err != nil {
		return err
	}
	guard, err := limits.NewOptimizationWorkGuard(ctx, "CloseHerdRowHoles", limits.MaxOptimizationWorkUnits)
	if err != nil {
		return err
	}
	var edgeAbductions []*layoutgraph.EdgeAbduction
	for _, seq := range g.Sequences {
		edgeAbductions = append(edgeAbductions, seq.EdgeAbductions...)
	}
	var txn *layoutgraph.Transaction
	defer func() {
		if txn != nil {
			txn.Release()
		}
	}()
	for {
		closed := false
		for _, container := range g.Nodes {
			if err := guard.Step(); err != nil {
				return err
			}
			holes, err := herdRowHoles(g, container, guard)
			if err != nil {
				return err
			}
			for _, hole := range holes {
				if txn == nil {
					txn, err = g.NewRequestTransaction(ctx, layoutgraph.TransactionOptions{AffectContainers: true})
					if err != nil {
						return err
					}
				}
				ok, err := closeHerdRowHole(ctx, g, txn, container, hole, edgeAbductions, guard)
				if err != nil {
					return err
				}
				if ok {
					// The container's other holes have moved.
					closed = true
					break
				}
			}
		}
		if !closed {
			return guard.Finish()
		}
	}
}

// rowHole is a free stretch of a row, from low to high along it, and how
// far everything past it moves back to leave the row's usual gap.
type rowHole struct {
	horizontal bool
	low, high  float64
	shift      float64
}

// spanAlong is where node lies along a row that runs along x when
// horizontal, along y otherwise.
func spanAlong(node *layoutgraph.Node, horizontal bool) (float64, float64) {
	if horizontal {
		return node.TopLeft.X, node.TopLeft.X + node.Width
	}
	return node.TopLeft.Y, node.TopLeft.Y + node.Height
}

// herdRowHoles returns the free stretches inside container's lined-up herd
// row that a member would fit in beside the row's usual gap, the lower
// median of the gaps between neighbouring members, in order along the row.
func herdRowHoles(g *layoutgraph.Graph, container *layoutgraph.Node, guard *limits.OptimizationWorkGuard) ([]rowHole, error) {
	children := g.Containers[container]
	if len(children) < 3 {
		return nil, nil
	}
	for _, child := range children {
		if child.TopLeft == nil {
			return nil, nil
		}
	}
	row, horizontal, err := linedUpHerd(children, guard)
	if err != nil || len(row) < 3 {
		return nil, err
	}
	byLow := func(a, b *layoutgraph.Node) bool {
		low, _ := spanAlong(a, horizontal)
		otherLow, _ := spanAlong(b, horizontal)
		if low == otherLow {
			return a.ID < b.ID
		}
		return low < otherLow
	}
	sortSliceExact(row, byLow)
	gaps := make([]float64, 0, len(row)-1)
	narrowest := math.Inf(1)
	for i, member := range row {
		low, high := spanAlong(member, horizontal)
		narrowest = math.Min(narrowest, high-low)
		if i > 0 {
			_, previousHigh := spanAlong(row[i-1], horizontal)
			gaps = append(gaps, low-previousHigh)
		}
	}
	xsort.Ordered(gaps)
	usual := gaps[(len(gaps)-1)/2]
	if usual < 0 {
		return nil, nil
	}
	rowLow, _ := spanAlong(row[0], horizontal)
	_, rowHigh := spanAlong(row[len(row)-1], horizontal)

	// The free stretches between what the container's children cover along
	// the row.
	sorted := append([]*layoutgraph.Node(nil), children...)
	sortSliceExact(sorted, byLow)
	var holes []rowHole
	_, reach := spanAlong(sorted[0], horizontal)
	for _, child := range sorted[1:] {
		if err := guard.Step(); err != nil {
			return nil, err
		}
		low, high := spanAlong(child, horizontal)
		if low > reach && reach >= rowLow && low <= rowHigh {
			if free := low - reach; free-usual >= math.Max(narrowest, 1) {
				holes = append(holes, rowHole{horizontal: horizontal, low: reach, high: low, shift: free - usual})
			}
		}
		reach = math.Max(reach, high)
	}
	return holes, nil
}

// linedUpHerd returns the herd members among children that share one line
// across their fence: the most members, of the side most members herd to,
// whose spans across the row all hold one member's middle. horizontal
// reports whether the row runs along x.
func linedUpHerd(children []*layoutgraph.Node, guard *limits.OptimizationWorkGuard) ([]*layoutgraph.Node, bool, error) {
	counts := map[geo.Orientation]int{}
	for _, child := range children {
		if child.HerdAssignment != nil {
			counts[child.HerdAssignment.Orientation]++
		}
	}
	orientation, most := geo.NONE, 0
	for _, side := range []geo.Orientation{geo.Top, geo.Right, geo.Bottom, geo.Left} {
		if counts[side] > most {
			orientation, most = side, counts[side]
		}
	}
	if most < 3 {
		return nil, false, nil
	}
	horizontal := orientation == geo.Top || orientation == geo.Bottom
	var best []*layoutgraph.Node
	for _, child := range children {
		if child.HerdAssignment == nil || child.HerdAssignment.Orientation != orientation {
			continue
		}
		low, high := spanAlong(child, !horizontal)
		middle := (low + high) / 2
		var line []*layoutgraph.Node
		for _, other := range children {
			if err := guard.Step(); err != nil {
				return nil, false, err
			}
			if other.HerdAssignment == nil || other.HerdAssignment.Orientation != orientation {
				continue
			}
			if otherLow, otherHigh := spanAlong(other, !horizontal); otherLow <= middle && middle <= otherHigh {
				line = append(line, other)
			}
		}
		if len(line) > len(best) {
			best = line
		}
	}
	return best, horizontal, nil
}

// closeHerdRowHole moves everything past hole back along the row: the
// children past it of container and of every container that a connection
// lined up across the row ties to what moves. Nothing in those containers
// may stand in the hole, and nothing that moves may be fixed or belong to a
// tree, hierarchy, sequence or cluster. The move is kept when it overlaps
// nothing and the connections are no longer for it.
func closeHerdRowHole(ctx context.Context, g *layoutgraph.Graph, txn *layoutgraph.Transaction, container *layoutgraph.Node, hole rowHole, edgeAbductions []*layoutgraph.EdgeAbduction, guard *limits.OptimizationWorkGuard) (bool, error) {
	band := map[*layoutgraph.Node]struct{}{container: {}}
	queue := []*layoutgraph.Node{container}
	var movers, moving []*layoutgraph.Node
	moves := map[*layoutgraph.Node]struct{}{}
	for scanned := 0; len(queue) > 0; {
		current := queue[0]
		queue = queue[1:]
		for _, child := range g.Containers[current] {
			if err := guard.Step(); err != nil {
				return false, err
			}
			low, high := spanAlong(child, hole.horizontal)
			if geo.PrecisionCompare(low, hole.high, geo.PRECISION) >= 0 {
				if _, already := moves[child]; !already {
					movers = append(movers, child)
					moving = append(moving, child)
					moves[child] = struct{}{}
					for _, descendant := range g.AllDescendantNodes(child, true) {
						if _, seenDesc := moves[descendant]; !seenDesc {
							moving = append(moving, descendant)
							moves[descendant] = struct{}{}
						}
					}
				}
			} else if geo.PrecisionCompare(high, hole.low, geo.PRECISION) > 0 {
				return false, nil
			}
		}
		for ; scanned < len(moving); scanned++ {
			node := moving[scanned]
			if node.FixedTopLeft != nil || node.Hierarchy != nil || node.Sequence != nil || node.Cluster != nil {
				return false, nil
			}
			if _, inTree := g.NodeToTree[node]; inTree {
				return false, nil
			}
			for _, e := range node.Edges {
				if err := guard.Step(); err != nil {
					return false, err
				}
				other := e.To
				if other == node {
					other = e.From
				}
				if _, moved := moves[other]; moved || !linedUpAcross(e, hole.horizontal) {
					continue
				}
				owner := other.Container
				if owner == nil {
					return false, nil
				}
				if _, in := band[owner]; !in {
					band[owner] = struct{}{}
					queue = append(queue, owner)
				}
			}
		}
	}
	if len(movers) == 0 {
		return false, nil
	}
	// Prune any mover whose ancestor container is also in movers, so
	// MoveWithChildren never translates nested descendants twice.
	moverSet := make(map[*layoutgraph.Node]struct{}, len(movers))
	for _, node := range movers {
		moverSet[node] = struct{}{}
	}
	filteredMovers := movers[:0]
	for _, node := range movers {
		hasMovingAncestor := false
		for anc := node.Container; anc != nil; anc = anc.Container {
			if _, ok := moverSet[anc]; ok {
				hasMovingAncestor = true
				break
			}
		}
		if !hasMovingAncestor {
			filteredMovers = append(filteredMovers, node)
		}
	}
	movers = filteredMovers
	// Every connection lined up across the row from what moves must end at
	// something that moves with it.
	for _, node := range moving {
		for _, e := range node.Edges {
			if err := guard.Step(); err != nil {
				return false, err
			}
			other := e.To
			if other == node {
				other = e.From
			}
			if _, moved := moves[other]; !moved && linedUpAcross(e, hole.horizontal) {
				return false, nil
			}
		}
	}

	before, err := alignedRowCost(ctx, g, edgeAbductions)
	if err != nil {
		return false, err
	}
	txn.Clear()
	if err := txn.UpdateState(); err != nil {
		return false, err
	}
	dx, dy := -hole.shift, 0.0
	if !hole.horizontal {
		dx, dy = 0, -hole.shift
	}
	txn.AddOp(func() error {
		for _, node := range movers {
			node.MoveWithChildren(dx, dy)
		}
		return nil
	})
	if err := txn.Commit(ctx); err != nil {
		txn.Clear()
		if layoutgraph.IsCandidateRejection(err) {
			return false, nil
		}
		return false, err
	}
	after, err := alignedRowCost(ctx, g, edgeAbductions)
	if err != nil {
		txn.Rollback()
		txn.Clear()
		return false, err
	}
	if geo.PrecisionCompare(after, before, geo.PRECISION) > 0 {
		txn.Rollback()
		txn.Clear()
		return false, nil
	}
	txn.Clear()
	return true, nil
}

// linedUpAcross reports whether e runs straight across a row that runs
// along x when horizontal, along y otherwise.
func linedUpAcross(e *layoutgraph.Edge, horizontal bool) bool {
	if e.From == nil || e.To == nil || e.From.TopLeft == nil || e.To.TopLeft == nil || !e.IsAxisAligned() {
		return false
	}
	if horizontal {
		return geo.PrecisionCompare(e.From.TopLeft.X+e.From.Width/2, e.To.TopLeft.X+e.To.Width/2, layoutgraph.AxisAlignmentTolerance) == 0
	}
	return geo.PrecisionCompare(e.From.TopLeft.Y+e.From.Height/2, e.To.TopLeft.Y+e.To.Height/2, layoutgraph.AxisAlignmentTolerance) == 0
}

// alignedRowCost is the measure axis alignment keeps its moves by.
func alignedRowCost(ctx context.Context, g *layoutgraph.Graph, edgeAbductions []*layoutgraph.EdgeAbduction) (float64, error) {
	length, err := placementcost.EdgeLength(ctx, g, placementcost.EdgeLengthOptions{EdgeAbductions: edgeAbductions, IncludeNodeSizes: true, EnforceMinimumGap: false, PenalizeDirection: true})
	if err != nil {
		return 0, err
	}
	alignment, err := placementcost.ContainerAlignmentCost(ctx, g)
	if err != nil {
		return 0, err
	}
	return length + alignment, nil
}
