package placementcost

import (
	"context"
	"math"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
)

// EdgeLengthPass scores a series of related placements on one goroutine.
// A trial can move most of a connected component by the same amount.
// Keep the crossings within that group and retest every other pair.
type EdgeLengthPass struct {
	Options  EdgeLengthOptions
	previous []crossingEdge
	pairs    []uint64
	total    int64
	disabled bool
}

// Score returns the same cost as EdgeLength with pass.Options.
func (pass *EdgeLengthPass) Score(ctx context.Context, g *layoutgraph.Graph) (float64, error) {
	return edgeLength(ctx, g, pass.Options, pass)
}

type crossingEdge struct {
	from, to   *layoutgraph.Node
	x, y, u, v float64
	dirty      bool
}

// Only reuse translations exact in float64. On this grid every difference,
// including the ones in SegmentsCross, fits in 43 significant bits. Comparing
// rounded displacements alone could miss a change at a segment endpoint.
func crossingCoordinate(x float64) bool {
	return math.Abs(x) < 1<<30 && x*4096 == math.Trunc(x*4096)
}

// Find a possible majority shift. Any choice is correct, since we verify
// both endpoints of every edge before reusing a single crossing.
func (pass *EdgeLengthPass) shift(segments []edgeCenters) (dx, dy float64) {
	votes := 0
	for i := range segments {
		x, y := segments[i].from.X-pass.previous[i].x, segments[i].from.Y-pass.previous[i].y
		if votes == 0 {
			dx, dy = x, y
		}
		if x == dx && y == dy {
			votes++
		} else {
			votes--
		}
	}
	return
}

// count needs no invalidation on rollback. Each comparison starts from the
// last geometry we counted, even if it belonged to a rejected candidate.
func (pass *EdgeLengthPass) count(p *scoringPoll, edges []*layoutgraph.Edge, scopes []*layoutgraph.Node, segments []edgeCenters) (int64, error) {
	n := len(edges)
	// Bound the pair table to 32 KiB. Contexts which poll on every
	// iteration retain the full scan and its exact cancellation points.
	if pass == nil || pass.disabled || p.done == nil || n < 128 || n > 512 {
		return countEdgeCrossingsExcludingSharedNodes(p, edges, scopes, segments)
	}
	fresh := len(pass.previous) != n
	if fresh {
		pass.previous = make([]crossingEdge, n)
		pass.pairs = make([]uint64, (n*n+63)/64)
		pass.total = 0
	}
	var dx, dy float64
	if !fresh {
		dx, dy = pass.shift(segments)
	}
	untracked := 0
	for i, e := range edges {
		s := &segments[i]
		x, y, u, v := s.from.X, s.from.Y, s.to.X, s.to.Y
		prev := &pass.previous[i]
		// For two unanchored edges in the root scope, edgesCanCross depends
		// only on endpoint identity. Recheck nested edges on every pass.
		if scopes[i] != nil || e.HasNestedAnchor() || !crossingCoordinate(x) || !crossingCoordinate(y) || !crossingCoordinate(u) || !crossingCoordinate(v) {
			untracked++
			if untracked > n/4 {
				// Nested or off-grid endpoints would force too many repeated scans.
				pass.disabled = true
				pass.previous, pass.pairs = nil, nil
				return countEdgeCrossingsExcludingSharedNodes(p, edges, scopes, segments)
			}
			*prev = crossingEdge{dirty: true}
			continue
		}
		dirty := prev.from != e.From || prev.to != e.To || x-prev.x != dx || y-prev.y != dy || u-prev.u != dx || v-prev.v != dy
		*prev = crossingEdge{from: e.From, to: e.To, x: x, y: y, u: u, v: v, dirty: dirty}
	}
	// Discard a partial update on cancellation or panic.
	current := pass.previous
	pass.previous = nil
	for i := range current {
		if !current[i].dirty {
			continue
		}
		// Visit a pair of changed edges only from the earlier one.
		start := 0
		if fresh {
			start = i + 1
		}
		for j := start; j < n; j++ {
			if err := p.at(j - start); err != nil {
				return 0, err
			}
			if j == i || j < i && current[j].dirty {
				continue
			}
			// The full scan calls SegmentsCross in graph order, including ties.
			a, b := min(i, j), max(i, j)
			first, second := &segments[a], &segments[b]
			crosses := first.overlaps(second) &&
				edgesCanCross(edges[a], edges[b], scopes[a], scopes[b]) &&
				layoutgraph.SegmentsCross(&first.from, &first.to, &second.from, &second.to)
			slot := a*n + b
			word, bit := &pass.pairs[slot>>6], uint64(1)<<uint(slot&63)
			if wasCrossing := *word&bit != 0; wasCrossing != crosses {
				*word ^= bit
				if crosses {
					pass.total++
				} else {
					pass.total--
				}
			}
		}
	}
	pass.previous = current
	return pass.total, p.check()
}
