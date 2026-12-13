package placement

import (
	"context"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/lib/geo"
)

// The optimizer changes positions, sizes and costs between passes. Reachability
// and ownership are constant outside spoke suppression. Keep the first walk's
// exact order (including ties on branch size). chargeOptimizerTranspose still
// reserves the full traversal work on every call.
type transposeBranch struct {
	pivot   *layoutgraph.Node
	nodes   []*layoutgraph.Node
	gap     float64
	blocked bool // the two adjacent nodes connect even without the rotated node
}

func (optim *sizedOptimizer) transposeBranch(ctx context.Context, node *layoutgraph.Node) *transposeBranch {
	g := optim.g
	if len(node.Edges) < 1 || len(node.Edges) > 2 || len(g.Nodes) < 3 || len(g.Nodes) > 192 ||
		len(g.Clusters) != 0 || len(g.Sequences) != 0 || optim.scores.suspended || ctx.Done() == nil {
		return nil
	}
	if b := optim.branches[node]; b != nil {
		b.gap = optim.spatialIndex.maxSafeDelta
		return b
	}
	if optim.branches == nil {
		optim.branches = make(map[*layoutgraph.Node]*transposeBranch)
	}
	b := new(transposeBranch)
	optim.branches[node] = b
	b.gap = optim.spatialIndex.maxSafeDelta
	return b
}

const allRotations = 0b111

type rotationProjection struct {
	positions [4][3]geo.Point
	flat      bool
}

// Only project small branches of leaves. Containers can wrap themselves
// around children but do not reposition the children. There are no cluster
// or sequence syncs on the graphs admitted by transposeBranch.
func (p *rotationProjection) prepare(g *layoutgraph.Graph, node *layoutgraph.Node, b *transposeBranch) bool {
	if len(b.nodes) > len(p.positions) {
		return false
	}
	for i, n := range b.nodes {
		if n == b.pivot || n.Graph != g || !optimizerLeaf(n) || n.Cluster != nil || n.Sequence != nil || n.TopLeft == nil ||
			!slices.Contains(g.Nodes, n) || slices.Contains(b.nodes[:i], n) {
			return false
		}
	}
	// Running (or skipping) a projected score must not initialize a graph
	// cost from a different set of positions. The local score reads crossing
	// costs only for edges between table columns.
	costs := g.RoutingCosts()
	if costs.Turn == 0 || node.Graph != g {
		return false
	}
	for _, e := range node.Edges {
		adj := node.Adjacent(e)
		if adj.Graph != g {
			return false
		}
		if costs.Crossing == 0 {
			for _, incident := range adj.Edges {
				if incident.IsBetweenTableColumns() {
					return false
				}
			}
			if e.IsBetweenTableColumns() {
				return false
			}
		}
	}
	p.flat = true
	for c := range g.Containers {
		if c != nil && c.TopLeft != nil {
			p.flat = false
			break
		}
	}
	return true
}

func (p *rotationProjection) unblocked(g *layoutgraph.Graph, b *transposeBranch) uint8 {
	mask := uint8(allRotations)
	for j, n := range b.nodes {
		pos := *n.TopLeft
		for i := range 3 {
			target := rotationTarget(n, g, b.pivot, pos, true)
			// MoveAbsWithChildren translates by a delta. A rounded target by
			// itself need not be the resulting floating-point position.
			if pos != target {
				pos.X += target.X - pos.X
				pos.Y += target.Y - pos.Y
			}
			p.positions[j][i] = pos
			if mask&(1<<i) == 0 {
				continue
			}
			right, bottom := pos.X+n.Width+b.gap, pos.Y+n.Height+b.gap
			for _, x := range g.Nodes {
				if x.TopLeft == nil || pos.X > x.TopLeft.X+x.Width+b.gap || right < x.TopLeft.X ||
					pos.Y > x.TopLeft.Y+x.Height+b.gap || bottom < x.TopLeft.Y {
					continue
				}
				if x.Container != n.Container || !optimizerLeaf(x) || x.Cluster != nil || x.Sequence != nil || slices.Contains(b.nodes, x) {
					continue
				}
				// Transactions exempt existing padded overlaps in *either*
				// direction. A fresh one with a stationary sibling must fail.
				if n.DoesOverlapAt(x, &pos) && !n.DoesOverlap(x) && !x.DoesOverlap(n) {
					mask &^= 1 << i
					break
				}
			}
		}
		if mask == 0 {
			break
		}
	}
	return mask
}

// With no positioned containers the transaction can only change these
// coordinates. A rotation that cannot beat the original score cannot beat
// an earlier improvement either. Restore by assignment even on a panic.
func (p *rotationProjection) improving(nodes []*layoutgraph.Node, mask uint8, score func() (float64, error), baseline float64) uint8 {
	var start [4]geo.Point
	for j, n := range nodes {
		start[j] = *n.TopLeft
	}
	defer func() {
		for j, n := range nodes {
			*n.TopLeft = start[j]
		}
	}()
	for i := range 3 {
		if mask&(1<<i) == 0 {
			continue
		}
		for j, n := range nodes {
			*n.TopLeft = p.positions[j][i]
		}
		length, err := score()
		if err == nil && geo.PrecisionCompare(length, baseline, geo.PRECISION) >= 0 {
			mask &^= 1 << i
		}
	}
	return mask
}
