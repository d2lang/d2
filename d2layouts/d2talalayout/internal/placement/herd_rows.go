package placement

import (
	"context"
	"errors"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
)

// A herd is the set of children of a container that connect to nodes inside
// one sibling container (proximity.AssignHerds). Placement draws each member
// toward its fence, the side of the container that faces the sibling, and
// keeps the members near one another. The sized optimizer looks for a node's
// place around the median of its neighbours. A member with no connection
// inside its container has only the other members for neighbours, so it
// looks around the middle of the row they form, out of reach of the free
// places at either end. A member left a row behind stays there: crossing to
// the other side of the row would move the fence and leave every other
// member behind it.

// herdRowsFenceMargin is how many cells past either end of a row the line-up
// offers, room for the gap a member keeps from its neighbour.
const herdRowsFenceMargin = 3

type herdRowsKey struct{}

// WithHerdRows marks a layout as a herd-row trial: once the sized optimizer
// has settled a level, each herd member it left a row behind its fence is
// offered the free places on the fence along the row, and moves to the best
// of them when its own score there is lower, as at temperature zero. The
// trial is kept only when the completed-layout score prefers it.
func WithHerdRows(ctx context.Context) context.Context {
	return context.WithValue(ctx, herdRowsKey{}, true)
}

func herdRows(ctx context.Context) bool {
	return ctx.Value(herdRowsKey{}) != nil
}

// RequireHerdMove restricts one trial to changed placements. Never reuse
// its context for subsequent passes, which may have different geometry.
func RequireHerdMove(ctx context.Context) context.Context {
	return context.WithValue(ctx, herdRowsKey{}, new(bool))
}

// UnchangedHerdTrial reports a trial that required movement and left
// every coordinate unchanged.
func UnchangedHerdTrial(ctx context.Context) bool {
	moved, _ := ctx.Value(herdRowsKey{}).(*bool)
	return moved != nil && !*moved
}

// HerdRowsProbe records whether a placement left a herd member a row behind
// its fence beside members on the fence, which a herd-row trial could move.
type HerdRowsProbe struct {
	Staggered bool
	CanClose  bool
}

type herdRowsProbeKey struct{}

// WithHerdRowsProbe lets placements under ctx report to probe.
func WithHerdRowsProbe(ctx context.Context, probe *HerdRowsProbe) context.Context {
	return context.WithValue(ctx, herdRowsProbeKey{}, probe)
}

// settleHerds lines the level's herds up in a herd-row trial. Otherwise it
// only reports to the probe whether the trial would have a member to move.
func (optim *sizedOptimizer) settleHerds(ctx context.Context) error {
	if herdRows(ctx) {
		changed, err := optim.lineUpHerds(ctx)
		if moved, _ := ctx.Value(herdRowsKey{}).(*bool); moved != nil && changed {
			*moved = true
		}
		return err
	}
	probe, _ := ctx.Value(herdRowsProbeKey{}).(*HerdRowsProbe)
	if probe == nil || probe.Staggered {
		return nil
	}
	guard, err := limits.NewOptimizationWorkGuard(ctx, "HerdRowsProbe", limits.MaxOptimizationWorkUnits)
	if err != nil {
		return err
	}
	for _, node := range optim.g.Nodes {
		err := guard.Step()
		var row fenceRow
		if err == nil {
			row, err = optim.fenceRowOf(node, guard)
		}
		if errors.Is(err, limits.ErrOptimizationResourceLimit) {
			// The probe only decides whether a trial runs; it never fails
			// the placement it watches.
			return nil
		}
		if err != nil {
			return err
		}
		if row.cells() > 0 {
			probe.Staggered = true
			break
		}
	}
	return guard.Finish()
}

// lineUpHerds offers each herd member left a row behind its fence the places
// on the fence along the row, one cell apart, and moves it to the best of
// them when its own score there is lower than where it stands.
func (optim *sizedOptimizer) lineUpHerds(ctx context.Context) (changed bool, err error) {
	var txGuard *limits.WorkGuard
	ctx, txGuard, err = layoutgraph.EnsureTransactionWorkGuard(ctx, "LineUpHerdsTransactions")
	if err != nil {
		return false, err
	}
	guard, err := limits.NewOptimizationWorkGuard(ctx, "LineUpHerds", limits.MaxOptimizationWorkUnits)
	if err != nil {
		return false, err
	}
	defer optim.mutationScratch.release()
	snapshot, err := captureOptimizerMutationStateInto(optim.g, guard, &optim.mutationScratch)
	if err != nil {
		return false, err
	}
	complete := false
	optim.txGuard = txGuard
	defer func() {
		optim.txGuard = nil
		if recovered := recover(); recovered != nil {
			snapshot.restore()
			optim.scores.invalidate()
			panic(recovered)
		}
		if !complete {
			snapshot.restore()
			optim.scores.invalidate()
		}
	}()
	for _, node := range optim.g.Nodes {
		if err := guard.Step(); err != nil {
			return false, err
		}
		row, err := optim.fenceRowOf(node, guard)
		if err != nil {
			return false, err
		}
		if row.cells() == 0 {
			continue
		}
		if err := guard.Add(uint64(row.cells())); err != nil {
			return false, err
		}
		places := row.places()
		if err := optim.rebuildSpatialIndex(guard); err != nil {
			return false, err
		}
		moved, err := optim.moveNodeToBest(ctx, node, places, true, false, guard)
		if err != nil {
			return false, err
		}
		optim.recordMove(node, moved)
		// Moving back may still leave descendant coordinates on different bits.
		changed = changed || moved || !optim.moveExact
		if moved {
			if err := optim.syncHerdFencesGuarded(guard); err != nil {
				return false, err
			}
		}
	}
	if err := guard.Finish(); err != nil {
		return false, err
	}
	complete = true
	return changed, nil
}

// fenceRow is the line of places on a herd fence that a member left behind
// it can take: cells first to last along the fence, at across.
type fenceRow struct {
	horizontal   bool
	across, cell float64
	first, last  float64
}

func (row fenceRow) cells() int {
	if row.cell == 0 || row.last < row.first {
		return 0
	}
	return int(row.last-row.first) + 1
}

func (row fenceRow) places() []geo.Point {
	places := make([]geo.Point, 0, row.cells())
	for i := row.first; i <= row.last; i++ {
		if row.horizontal {
			places = append(places, geo.Point{X: i * row.cell, Y: row.across})
		} else {
			places = append(places, geo.Point{X: row.across, Y: i * row.cell})
		}
	}
	return places
}

// fenceRowOf returns the places on node's fence from beside the first member
// on the fence to beside the last, when node is a herd member the optimizer
// may move and it stands at least a cell behind its fence. The row is empty
// otherwise, or when no other member is on the fence.
func (optim *sizedOptimizer) fenceRowOf(node *layoutgraph.Node, guard *limits.OptimizationWorkGuard) (fenceRow, error) {
	herd := node.HerdAssignment
	cell := optim.cellSize
	if herd == nil || node.TopLeft == nil || node.FixedTopLeft != nil ||
		node.Width > 100*cell || node.Height > 100*cell || fenceGap(node) < cell {
		return fenceRow{}, nil
	}
	for anc, depth := node.Container, 0; anc != nil && depth < layoutgraph.MaxTopologyDepth; anc, depth = anc.Container, depth+1 {
		if anc.Shape.AspectRatio1() {
			return fenceRow{}, nil
		}
	}
	if _, inTree := optim.g.NodeToTree[node]; inTree {
		return fenceRow{}, nil
	}
	if len(node.Edges) == 0 {
		// The optimizer leaves such a node where it is unless a near of it
		// lies in its container.
		usable := false
		for near := range node.Nears {
			if err := guard.Step(); err != nil {
				return fenceRow{}, err
			}
			inside, err := optimizerIsDescendantOf(near, node.Container, guard)
			if err != nil {
				return fenceRow{}, err
			}
			if inside {
				usable = true
				break
			}
		}
		if !usable {
			return fenceRow{}, nil
		}
	}
	horizontal := herd.Orientation == geo.Top || herd.Orientation == geo.Bottom
	low, high := math.Inf(1), math.Inf(-1)
	for _, other := range optim.g.Nodes {
		if err := guard.Step(); err != nil {
			return fenceRow{}, err
		}
		if other == node || other.TopLeft == nil || other.HerdAssignment == nil || other.HerdAssignment.Orientation != herd.Orientation {
			continue
		}
		if gap := fenceGap(other); gap < 0 || gap >= cell {
			continue
		}
		if horizontal {
			low, high = math.Min(low, other.TopLeft.X), math.Max(high, other.TopLeft.X+other.Width)
		} else {
			low, high = math.Min(low, other.TopLeft.Y), math.Max(high, other.TopLeft.Y+other.Height)
		}
	}
	if low > high {
		return fenceRow{}, nil
	}
	row := fenceRow{horizontal: horizontal, cell: cell}
	size := node.Width
	if !horizontal {
		size = node.Height
	}
	switch herd.Orientation {
	case geo.Top, geo.Left:
		row.across = math.Ceil(herd.Val/cell) * cell
	case geo.Bottom:
		row.across = math.Floor((herd.Val-node.Height)/cell) * cell
	case geo.Right:
		row.across = math.Floor((herd.Val-node.Width)/cell) * cell
	}
	row.first = math.Floor((low-size)/cell) - herdRowsFenceMargin
	row.last = math.Ceil(high/cell) + herdRowsFenceMargin
	for _, v := range []float64{row.across, row.first, row.last} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return fenceRow{}, nil
		}
	}
	if row.last-row.first+1 > maxOptimizerPlacementCandidates {
		return fenceRow{}, nil
	}
	return row, nil
}

// fenceGap is how far node stands inside its herd fence, as the placement
// cost measures it.
func fenceGap(node *layoutgraph.Node) float64 {
	herd := node.HerdAssignment
	switch herd.Orientation {
	case geo.Top:
		return node.TopLeft.Y - herd.Val
	case geo.Bottom:
		return herd.Val - (node.TopLeft.Y + node.Height)
	case geo.Left:
		return node.TopLeft.X - herd.Val
	case geo.Right:
		return herd.Val - (node.TopLeft.X + node.Width)
	}
	return 0
}
