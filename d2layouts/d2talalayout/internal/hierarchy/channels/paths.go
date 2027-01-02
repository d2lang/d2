package channels

import "math/bits"

// Moving a lane through one row may merely push a crossing into the
// next gap. Choose all the intermediate positions on one wire together.
// A bit records which side of a link the path takes. A changed bit
// between the ends of a strip costs one crossing.
func (p *plan) relaxPaths() error {
	if p.crossings == 0 || p.slots == 0 || len(p.wires) > 64 || p.slots > 320 || p.rowPorts || p.regularRanks() {
		return nil
	}
	for i := range p.cells {
		if len(p.cells[i].spine) > 0 {
			return nil
		}
	}
	var path []fanStep
	for pass := range 3 {
		before := p.crossings
		for j := range p.wires {
			if pass%2 != 0 {
				j = len(p.wires) - 1 - j
			}
			w := &p.wires[j]
			if len(w.path) < 2 {
				continue
			}
			path = storage(path, len(w.path))
			gain, err := p.movePath(w, path)
			if err != nil {
				return err
			}
			p.crossings -= gain
			if p.crossings == 0 {
				return nil
			}
		}
		if before == p.crossings {
			break
		}
	}
	return nil
}

func (p *plan) movePath(w *wire, parents []fanStep) (int, error) {
	var a, b [64]int
	cost, next := &a, &b
	initial := 0
	for k, l := range w.path {
		first, last := laneRange(l.a)
		lo, hi := laneRange(l.b)
		if last > 64 || hi > 64 {
			return 0, nil
		}
		if err := p.guard.Add(int64(len(l.channel.links) + last*hi)); err != nil {
			return 0, err
		}
		var left, right [64]uint64
		for i, o := range l.channel.links {
			if l.a == o.a || l.b == o.b || freeFramePort(l, o) {
				continue
			}
			markSide(l.a, o.a, 1<<i, &left)
			markSide(l.b, o.b, 1<<i, &right)
		}
		if first > 0 {
			left[first] |= left[0]
		}
		if lo > 0 {
			right[lo] |= right[0]
		}
		for i := first + 1; i < last; i++ {
			left[i] |= left[i-1]
		}
		for i := lo + 1; i < hi; i++ {
			right[i] |= right[i-1]
		}
		pos := lanePosition(l.a)
		initial += bits.OnesCount64(left[pos] ^ right[lanePosition(l.b)])
		for j := lo; j < hi; j++ {
			best, prev := cost[pos]+bits.OnesCount64(left[pos]^right[j]), pos
			for i := first; i < last && best > 0; i++ {
				if x := cost[i] + bits.OnesCount64(left[i]^right[j]); x < best {
					best, prev = x, i
				}
			}
			next[j] = best
			parents[k][j] = uint8(prev)
		}
		cost, next = next, cost
	}
	if cost[0] >= initial {
		return 0, nil
	}
	pos := 0
	for i := len(w.path) - 1; i > 0; i-- {
		v := w.path[i].a
		pos = int(parents[i][pos])
		if pos == v.order {
			continue
		}
		r := &v.parent.rows[v.rank]
		if v.order < pos {
			copy(r.cells[v.order:pos], r.cells[v.order+1:pos+1])
		} else {
			copy(r.cells[pos+1:v.order+1], r.cells[pos:v.order])
		}
		r.cells[pos] = v
		r.index(v.parent)
	}
	return initial - cost[0], nil
}

func lanePosition(v *cell) int {
	if v.node != nil {
		return 0
	}
	return v.order
}

func laneRange(v *cell) (int, int) {
	if v.node != nil {
		return 0, 1
	}
	row := v.parent.rows[v.rank].cells
	lo, hi := v.order, v.order+1
	for lo > 0 && row[lo-1].group == v.group {
		lo--
	}
	for hi < len(row) && row[hi].group == v.group {
		hi++
	}
	return lo, hi
}

func markSide(v, u *cell, bit uint64, before *[64]uint64) {
	if v.node == nil {
		for u.depth > v.depth {
			u = u.parent
		}
		if v.parent == u.parent && v.rank == u.rank && v.group == u.group {
			pos := u.order
			if pos < v.order {
				pos++
			}
			if pos < len(before) {
				before[pos] |= bit
			}
			return
		}
	}
	if u.key < v.key {
		before[0] |= bit
	}
}
