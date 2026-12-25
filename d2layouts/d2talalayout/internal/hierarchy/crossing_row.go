package hierarchy

import (
	"cmp"
	"math"

	"github.com/d2lang/d2/lib/geo"
)

// Between swaps of siblings the opposite ranks are fixed. Each sibling's
// descendants occupy consecutive ranks and move with it. Keep their segments
// in their original sorted order, and exchange whole blocks instead of
// rebuilding and sorting a row of segments for every proposal.
type crossingBlock struct {
	rank, start, end int
}

type crossingRow struct {
	nodes        []*placementNode
	scratch      *crossingScratch
	above, below bool
	blocks       []crossingBlock
	crossings    int64
}

// Check the same rank order that computeLevelRanks will produce after a move.
// Initial dummy ranks can still coincide with a descendant's rank.
func contiguousRanks(nodes []*placementNode, level, next int) int {
	for _, n := range nodes {
		if n.level != level || n.rank != next {
			return -1
		}
		next++
		if len(n.children) > 0 {
			next = contiguousRanks(n.children, level, next)
			if next < 0 {
				return -1
			}
		}
	}
	return next
}

func (s *crossingScratch) row(nodes []*placementNode, above, below bool) (crossingRow, float64) {
	seg := s.crossLevelSegments(nodes, above, below)
	r := crossingRow{nodes: nodes, scratch: s, above: above, below: below, crossings: s.countCrossings(seg)}
	length := addLengths(seg)
	if len(nodes) < 2 {
		return r, length
	}
	level := nodes[0].level
	if contiguousRanks(nodes, level, nodes[0].rank) < 0 {
		return r, length
	}
	s.blocks = s.blocks[:0]
	j, first, second := 0, 0, 0
	for i, n := range nodes {
		start := j
		for j < len(seg) && (i+1 == len(nodes) || seg[j].Start.X < float64(nodes[i+1].rank)) {
			e := seg[j]
			if math.Abs(e.Start.Y-e.End.Y) != 1 {
				return r, length
			}
			j++
		}
		s.blocks = append(s.blocks, crossingBlock{rank: n.rank, start: start, end: j})
		if size := j - start; size > first {
			first, second = size, first
		} else if size > second {
			second = size
		}
	}
	// A pair of dense blocks can cost more to compare than a fresh count.
	if len(seg) > 256 && first*second > len(seg) {
		return r, length
	}
	r.blocks = s.blocks
	return r, length
}

// In one strip, two wires cross iff their ranks are in opposite order.
// Reversing the start order adds one crossing for ordered ends and removes
// one for inverted ends. A shared end contributes zero in both positions.
func (r *crossingRow) delta(i, j int) int64 {
	a, b := r.blocks[i], r.blocks[j]
	seg := r.scratch.segments
	var d int64
	for _, x := range seg[a.start:a.end] {
		for _, y := range seg[b.start:b.end] {
			if x.End.Y == y.End.Y {
				d += int64(cmp.Compare(y.End.X, x.End.X))
			}
		}
	}
	return d
}

func (r *crossingRow) swap(i, j int) {
	r.nodes[i], r.nodes[j] = r.nodes[j], r.nodes[i]
	if r.blocks == nil || i == j {
		return
	}
	if i > j {
		i, j = j, i
	}
	r.crossings += r.delta(i, j)
	for k := i + 1; k < j; k++ {
		r.crossings += r.delta(i, k) + r.delta(k, j)
	}
	r.blocks[i], r.blocks[j] = r.blocks[j], r.blocks[i]
}

// Even an equal-crossing proposal can win by one floating point bit.
// Sum in the new rank order, with the same arithmetic as addLengths.
func (r *crossingRow) score(ceiling int64) (int64, float64) {
	if r.blocks == nil {
		seg := r.scratch.crossLevelSegments(r.nodes, r.above, r.below)
		return r.scratch.countCrossings(seg), addLengths(seg)
	}
	if r.crossings > ceiling {
		return r.crossings, math.Inf(1)
	}
	length := 0.0
	for i, b := range r.blocks {
		shift := float64(r.nodes[i].rank - b.rank)
		for _, s := range r.scratch.segments[b.start:b.end] {
			length += geo.EuclideanDistance(s.Start.X+shift, s.Start.Y, s.End.X, s.End.Y)
		}
	}
	return r.crossings, length
}
