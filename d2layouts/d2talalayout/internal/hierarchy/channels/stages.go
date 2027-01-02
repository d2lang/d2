package channels

import (
	"math/bits"
	"slices"
)

// Moving a set of terminals in just one stage may create crossings
// on both sides. Optimize the orders of a series of stages jointly.
// The terminal order maps each old column to its new column. A link
// that bypasses the stage can also switch sides.
const stageWidth = 7

type stageMove struct {
	order          [stageWidth]int8
	flip           bool
	before, after  uint64
	cost, previous int
}

// Each bit represents a pair of links. A crossing is a disagreement
// about their relative order at opposite ends of a channel.
type stageMask struct {
	base, lane uint64
	reversed   [stageWidth][stageWidth]uint64
}

func stagePairs(links []*link, incoming bool) stageMask {
	var m stageMask
	bit := uint64(1)
	for i, x := range links {
		for _, y := range links[:i] {
			if x.a == y.a || x.b == y.b {
				continue
			}
			u, v := x.a, y.a
			positive := x.startKey() < y.startKey()
			if incoming {
				u, v = x.b, y.b
				positive = x.endKey() < y.endKey()
			}
			if positive {
				m.base |= bit
			}
			if u.node == nil || v.node == nil {
				m.lane |= bit
			} else {
				m.reversed[max(u.order, v.order)][min(u.order, v.order)] |= bit
			}
			bit <<= 1
		}
	}
	return m
}

func (p *plan) stageOrder() error {
	if len(p.wires) == 0 || p.rowPorts || p.dock {
		return nil
	}
	f := p.wires[0].from.parent
	if len(f.edges) != len(p.wires) || len(f.rows) != len(f.children) || len(f.rows) < 2 || len(f.rows) > 64 {
		return nil
	}
	for i := range p.wires {
		w := &p.wires[i]
		if w.start.parent != w.from || w.end.parent != w.to {
			return nil
		}
	}
	for _, v := range f.children {
		if len(v.rows) != 1 || len(v.loose) != 0 || len(v.children) == 0 || len(v.children) > stageWidth || len(v.rows[0].cells) != len(v.children) {
			return nil
		}
	}
	// With at most eleven links all comparisons fit in a word.
	// Only one bypass per rank can move freely from side to side.
	for _, r := range f.rows {
		if len(r.links) > 11 || len(r.cells) > 2 || r.stage() == nil {
			return nil
		}
	}
	moves := make([][]stageMove, len(f.rows))
	for i, r := range f.rows {
		var before []*link
		if i > 0 {
			before = f.rows[i-1].links
		}
		var err error
		moves[i], err = p.stageMoves(&r, before)
		if err != nil {
			return err
		}
	}
	// For each order, keep the least expensive prefix ending in
	// it. Only the immediately preceding stage affects the cost.
	best := 0
	for i := 1; i < len(moves); i++ {
		if err := p.guard.Add(int64(len(moves[i]) * len(moves[i-1]))); err != nil {
			return err
		}
		best = 0
		prev := moves[i-1]
		current := moves[i][:0]
		for _, m := range moves[i] {
			m.cost = p.crossings
			for k := range prev {
				if q := prev[k].cost + bits.OnesCount64(prev[k].after^m.before); q < m.cost {
					m.cost, m.previous = q, k
				}
			}
			if m.cost >= p.crossings {
				continue
			}
			if len(current) == 0 || m.cost < current[best].cost {
				best = len(current)
			}
			current = append(current, m)
		}
		if len(current) == 0 {
			return nil
		}
		moves[i] = current
	}
	p.crossings = moves[len(moves)-1][best].cost
	for i := len(f.rows) - 1; i >= 0; i-- {
		m := moves[i][best]
		r := f.rows[i].cells
		if m.flip {
			slices.Reverse(r)
		}
		cells := f.rows[i].stage().cells
		var ordered [stageWidth]*cell
		for j, x := range cells {
			ordered[m.order[j]] = x
		}
		copy(cells, ordered[:])
		best = m.previous
	}
	p.root.index(0, 1)
	return nil
}

// A stage is the only real frame at its rank.
func (r *row) stage() *row {
	var inner *row
	for _, v := range r.cells {
		if v.node == nil {
			continue
		}
		if inner != nil || len(v.rows) != 1 {
			return nil
		}
		inner = &v.rows[0]
	}
	return inner
}

// Exhaust the permutations through five terminals. A wider stage
// gets its current order and every transposition of two adjacent
// blocks, one for each choice of three cuts in the row.
func (p *plan) stageMoves(r *row, before []*link) ([]stageMove, error) {
	n := len(r.stage().cells)
	size := 1 + (n+1)*n*(n-1)/6
	if n <= 5 {
		size = []int{1, 1, 2, 6, 24, 120}[n]
	}
	size *= len(r.cells)
	if err := p.guard.Add(int64(size * (len(before)*len(before) + len(r.links)*len(r.links) + n))); err != nil {
		return nil, err
	}
	moves := make([]stageMove, 0, size)
	in, out := stagePairs(before, true), stagePairs(r.links, false)
	var ord [stageWidth]int8
	add := func() {
		m := stageMove{order: ord, before: in.base, after: out.base}
		for x, a := range ord[:n] {
			for y, b := range ord[:x] {
				if a < b {
					m.before ^= in.reversed[x][y]
					m.after ^= out.reversed[x][y]
				}
			}
		}
		moves = append(moves, m)
		if len(r.cells) == 2 {
			m.flip = true
			m.before ^= in.lane
			m.after ^= out.lane
			moves = append(moves, m)
		}
	}
	for j := range n {
		ord[j] = int8(j)
	}
	if n <= 5 {
		var visit func(int)
		visit = func(i int) {
			if i == n {
				add()
				return
			}
			for j := i; j < n; j++ {
				ord[j], ord[i] = ord[i], ord[j]
				visit(i + 1)
				ord[j], ord[i] = ord[i], ord[j]
			}
		}
		visit(0)
		return moves, nil
	}
	add()
	for a := 0; a < n; a++ {
		for b := a + 1; b < n; b++ {
			for c := b + 1; c <= n; c++ {
				for j := range n {
					ord[j] = int8(j)
					if a <= j && j < b {
						ord[j] += int8(c - b)
					} else if b <= j && j < c {
						ord[j] -= int8(b - a)
					}
				}
				add()
			}
		}
	}
	return moves, nil
}
