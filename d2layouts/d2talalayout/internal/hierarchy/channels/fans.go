package channels

import (
	"math/bits"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/internal/xsort"
)

// One bit per link at a cut. The two outer gaps mean that a row of
// fanWidth cells has fanWidth+1 possible insertion positions.
const (
	fanWidth  = 64
	fanCells  = 96
	fanLevels = 64
)

type fanSearch struct {
	spare      *plan
	rows       []fanRow
	totals     []int
	masks      []uint64
	steps      []fanStep
	arms       [fanWidth]fanArm
	num        int
	lo, hi     int
	initial    int
	fixedPorts bool
}

// Remove a vertex and its incident paths. A wire between two free
// positions crosses precisely the links which change sides. At most
// 64 links per strip lets one XOR and population count score the move.
type fanRow struct {
	slots         int
	real          bool
	orderedAfter  bool // next gap order refines this one, or vice versa
	total         []int
	before, after []uint64
}

type fanStep [fanWidth + 1]uint8

type fanArm struct{ wire, first, start, dir int }

func (p *plan) canRefitFans() bool {
	if p.crossings == 0 || p.rowPorts || p.slots == 0 || p.slots > 320 || len(p.cells) > fanCells {
		return false
	}
	return p.singleScope()
}

// In a single scope the ranks can be changed without rerouting a
// parent or child. A whole frame may act as one terminal, provided no
// path passes through it. Isolated cells live outside the ordered rows.
func (p *plan) singleScope() bool {
	f := p.wires[0].from.parent
	if len(f.edges) != len(p.wires) || len(f.spine) > 0 || len(f.rows) > fanLevels || p.regularRanks() {
		return false
	}
	for i := range p.wires {
		w := &p.wires[i]
		if w.start != w.from || w.end != w.to || w.start.node.IsTable() || w.end.node.IsTable() {
			return false
		}
	}
	return true
}

// Reinsert a whole fan as a unit. The search keeps one cost per
// gap, summing the best path from each opposite terminal. Rebuilding
// one promising candidate is much cheaper than trying every position.
func (p *plan) refitFans(search *fanSearch, reverse bool) error {
	if !p.canRefitFans() {
		return nil
	}
	return p.refitRow(search, reverse, false)
}

// Frames compete with each other for positions in the outer rows.
// Score just the common portion of each path when choosing a rank.
// Inside each frame its individual ports still have their own order.
func (p *plan) refitFrames(search *fanSearch, reverse bool) error {
	if p.crossings == 0 || p.rowPorts || p.slots > 320 || len(p.cells) > fanCells {
		return nil
	}
	f := p.root
	if len(f.edges) == 0 || len(f.edges) > fanWidth || len(f.rows) > fanLevels ||
		len(p.cells) == len(f.children)+1 || p.regularRanks() || p.singleScope() {
		return nil
	}
	search.fixedPorts = reverse
	return p.refitRow(search, reverse, true)
}

func (p *plan) refitRow(search *fanSearch, reverse, frames bool) error {
	f := p.wires[0].from.parent
	if frames {
		f = p.root
	}
	for i := range p.wires {
		p.wires[i].track = i
	}

	// Keep one trial drawing and the same dynamic programming tables
	// across both passes and the two topological orders.
	search.rows = storage(search.rows, 2*min(len(f.children), fanLevels)+1)
	if search.steps == nil {
		search.steps = make([]fanStep, 0, 2*(p.slots+len(p.wires)))
	}
	for idx := range p.cells {
		if reverse {
			idx = len(p.cells) - idx - 1
		}
		if p.crossings == 0 {
			break
		}
		f = p.wires[0].from.parent
		if frames {
			f = p.root
		}
		center := &p.cells[idx]
		if center.parent != f || center.group < 1 || len(center.before)+len(center.after) > fanWidth {
			continue
		}

		if len(f.rows)*2 >= cap(search.rows) {
			break
		}
		if err := search.bounds(center, p.guard); err != nil {
			return err
		}
		if search.initial == 0 {
			continue
		}
		if !search.prepare(center, len(p.wires)+2*p.slots, reverse) {
			break
		}
		level, slot, err := search.solve(center, p.guard)
		if err != nil {
			return err
		}
		if level < 0 {
			continue
		}
		q, err := search.candidate(p, idx, level, slot, frames)
		if err != nil {
			return err
		}
		if q == nil {
			continue
		}
		search.spare = q
		if q.crossings < p.crossings {
			q.root.index(0, 1)
			*p, *q = *q, *p
		}
	}
	return nil
}

// Only move the center between its immediate predecessors and
// successors. Count crossings against all links in every visited strip.
func (s *fanSearch) bounds(center *cell, guard *limits.WorkGuard) error {
	f := center.parent
	s.lo, s.hi, s.initial = 0, 2*len(f.rows), 0
	for i, face := range [2][]*link{center.before, center.after} {
		for _, l := range face {
			if i == 0 {
				s.lo = max(s.lo, 2*l.wire.from.rank+2)
			} else {
				s.hi = min(s.hi, 2*l.wire.to.rank)
			}
			for _, q := range l.wire.path {
				if q.from.parent != f {
					continue
				}
				row := f.rows[q.from.rank].links
				if err := guard.Add(int64(len(row))); err != nil {
					return err
				}
				for _, o := range row {
					if (o.startKey()-q.startKey())*(o.endKey()-q.endKey()) < 0 && !freeFramePort(o, q) {
						s.initial++
					}
				}
			}
		}
	}

	return nil
}

func (s *fanSearch) prepare(center *cell, linksAndLanes int, reverse bool) bool {
	f := center.parent
	s.rows = s.rows[:2*len(f.rows)+1]
	rows := s.rows
	incident := func(w *wire) bool { return w.from == center || w.to == center }
	clear(rows)
	// Allocate one entry for each gap around a cell or an edge.
	// Cells include one through lane per skipped rank. The
	// adjacent strips have the same lanes plus each real edge.
	count := len(rows) + len(f.children) + linksAndLanes
	s.totals = storage(s.totals, count)
	s.masks = storage(s.masks, 2*count)
	clear(s.totals)
	clear(s.masks)
	next := 0
	for i := range rows {
		width := 1
		if i%2 == 1 {
			width += len(f.rows[i/2].cells)
		} else if i > 0 {
			width += len(f.rows[i/2-1].links)
		}
		rows[i].total = s.totals[next : next+width]
		rows[i].before = s.masks[next : next+width]
		rows[i].after = s.masks[count+next : count+next+width]
		next += width
	}
	// Odd indices are the real rows. Even ones allow a junction
	// just before or after a row without displacing its neighbors.
	for i, r := range f.rows {
		z := &rows[2*i+1]
		for _, v := range r.cells {
			v.target = float64(z.slots)
			if v != center && (v.node != nil || !incident(v.before[0].wire)) {
				z.slots++
				z.real = z.real || v.node != nil
			}
		}
		if z.slots > fanWidth {
			return false
		}
	}
	for i := 0; i+1 < len(f.rows); i++ {
		if len(f.rows[i].links) > fanWidth {
			return false
		}
		a, g, b := &rows[2*i+1], &rows[2*i+2], &rows[2*i+3]
		for j, l := range f.rows[i].links {
			if incident(l.wire) {
				continue
			}
			a.after[int(l.from.target)+1] |= 1 << j
			b.before[int(l.to.target)+1] |= 1 << j
		}
		for j := 1; j <= a.slots; j++ {
			a.after[j] |= a.after[j-1]
		}
		for j := 1; j <= b.slots; j++ {
			b.before[j] |= b.before[j-1]
		}
		if gap := 2*i + 2; gap < s.lo || gap > s.hi {
			continue
		}
		// Order each open strip by its endpoints, preserving
		// every pair that is already free of crossings.
		a.orderedAfter, g.orderedAfter = reverse, !reverse
		major, minor := b.before[:b.slots+1], a.after[:a.slots+1]
		if reverse {
			major, minor = minor, major
		}
		for j := 1; j < len(major); j++ {
			set := major[j] ^ major[j-1]
			for set != 0 {
				x := set & -set
				if set != x {
					for _, y := range minor {
						if y&set != 0 {
							x = (y & set) & -(y & set)
							break
						}
					}
				}
				g.after[g.slots+1] = g.after[g.slots] | x
				g.slots++
				set ^= x
			}
		}
		g.before = g.after
	}

	return true
}

// For each incident connection, walk from the fixed terminal
// to every possible position of the center. Keep the cheapest
// predecessor for each position for the reverse walk.
func (s *fanSearch) solve(center *cell, guard *limits.WorkGuard) (int, int, error) {
	s.num = 0
	s.steps = s.steps[:0]
	rows := s.rows
	lo, hi := s.lo, s.hi
	var x, y [fanWidth + 1]int
	cost, after := &x, &y
	for side, face := range [2][]*link{center.before, center.after} {
		for _, l := range face {
			w := l.wire
			from, end, dir := w.from, hi, 1
			if side == 1 {
				from, end, dir = w.to, lo, -1
			}
			start := 2*from.rank + 1
			s.arms[s.num] = fanArm{w.track, len(s.steps), start, dir}
			s.num++
			for d := start; d != end; {
				to := d + dir
				// A gap outside the allowed ranks cannot host the
				// center. Its masks are sorted by one neighboring row
				// and contain every mask of that row. Going straight
				// to the other row has the same minimum XOR distance.
				skip := to < lo || to > hi
				if skip {
					to += dir
					s.steps = append(s.steps, fanStep{})
				}
				prev, next := &rows[d], &rows[to]
				if err := guard.Add(int64((prev.slots + 1) * (next.slots + 1))); err != nil {
					return -1, 0, err
				}
				a, b := prev.after, next.before
				if side == 1 {
					a, b = prev.before, next.after
				}
				var step fanStep
				a = a[:prev.slots+1]
				b = b[:next.slots+1]
				// The first step has one fixed endpoint. Links at that
				// same port can take either side without a crossing.
				if d == start {
					slot := int(from.target)
					fixed := a[slot]
					free := fixed ^ a[slot+1]
					if s.fixedPorts && free != 0 && len(from.children) > 0 {
						path := w.channelPath()
						terminal := path[0]
						if side == 1 {
							terminal = path[len(path)-1]
						}
						for rest := free; rest != 0; rest &= rest - 1 {
							i := bits.TrailingZeros64(rest)
							o := terminal.channel.links[i]
							if freeFramePort(o, terminal) {
								continue
							}
							delta := o.startKey() - terminal.startKey()
							if side == 1 {
								delta = o.endKey() - terminal.endKey()
							}
							if delta != 0 {
								free &^= 1 << i
								if delta < 0 {
									fixed |= 1 << i
								}
							}
						}
					}
					for j, mask := range b {
						after[j] = min(s.initial, bits.OnesCount64((mask^fixed)&^free))
					}
				} else if !skip && rows[min(d, to)].orderedAfter && len(a) >= 9 && len(b) >= 9 {
					// Every other cut has two nested sets of masks.
					step = orderedCosts(cost[:len(a)], a, b, after[:len(b)], s.initial)
				} else {
					// Both lists only add bits. As r grows, a later
					// predecessor can only get cheaper relative to an
					// earlier one. The leftmost minimum never moves left.
					first := 0
					for j, r := range b {
						best := s.initial
						for u := first; u < len(a); u++ {
							score := cost[u] + bits.OnesCount64(r^a[u])
							if score < best {
								first, step[j], best = u, uint8(u), score
								if score == 0 {
									break
								}
							}
						}
						after[j] = best
					}
				}
				if to >= lo && to <= hi {
					for j := range b {
						next.total[j] += after[j]
					}
				}
				d = to
				s.steps = append(s.steps, step)
				cost, after = after, cost
			}
		}
	}
	slot, score, level := 0, s.initial, 2*center.rank+1
	for i := lo; i <= hi; i++ {
		for j, x := range rows[i].total[:rows[i].slots+1] {
			if x < score || x == score && (i == 2*center.rank+1 || level%2 == 0 && i%2 == 1) {
				slot, score, level = j, x, i
			}
		}
	}
	if score >= s.initial {
		return -1, 0, nil
	}
	return level, slot, nil
}

// On nested masks, the number of crossings between gaps is the absolute
// difference in their link counts. Each bit added also increases the
// numeric value, so comparing masks suffices to merge the two lists.
// Two linear passes find the best predecessor and keep leftmost ties.
func orderedCosts(cost []int, a, b []uint64, out []int, limit int) (step fanStep) {
	u, best, index := 0, limit, 0
	for j, mask := range b {
		y := bits.OnesCount64(mask)
		for u < len(a) && a[u] <= mask {
			if x := cost[u] - bits.OnesCount64(a[u]); x < best {
				best, index = x, u
			}
			u++
		}
		out[j] = limit
		if best+y < limit {
			out[j], step[j] = best+y, uint8(index)
		}
	}
	u, best = len(a)-1, limit+fanWidth
	for j := len(b) - 1; j >= 0; j-- {
		y := bits.OnesCount64(b[j])
		for u >= 0 && a[u] > b[j] {
			if x := cost[u] + bits.OnesCount64(a[u]); x <= best {
				best, index = x, u
			}
			u--
		}
		if best-y < out[j] {
			out[j], step[j] = best-y, uint8(index)
		}
	}
	return step
}

// Drop vacant rows, keeping the one chosen for the hub. Fixed nodes
// and through lanes get odd sort keys. Each even key inserts a member
// of the fan in the selected gap. Backtrack to recover those gaps.
func (s *fanSearch) candidate(p *plan, idx, level, slot int, frames bool) (*plan, error) {
	center := &p.cells[idx]
	f := center.parent
	rows := s.rows
	incident := func(w *wire) bool { return w.from == center || w.to == center }
	var index [2*fanLevels + 1]int
	height := 0
	for i, r := range rows {
		index[i] = -1
		if r.real || i == level {
			index[i] = height
			height++
		}
	}
	var ranks [fanCells]int
	for j := range p.cells {
		v := &p.cells[j]
		v.seen = j
		if v.parent == f && v.group > 0 {
			ranks[j] = index[2*v.rank+1]
		}
	}
	ranks[idx] = index[level]
	q := p.stagger(s.spare, f, height, ranks[:])
	ok, err := q.buildLanes()
	if err != nil || !ok {
		return nil, err
	}
	for _, v := range f.children {
		q.cells[v.seen].seen = 2*int(v.target) + 1
	}
	if frames {
		q.keepChildOrder(p)
	}
	for i, w := range p.wires {
		if w.from.parent != f || incident(&w) {
			continue
		}
		for _, l := range w.channelPath()[1:] {
			if y := index[2*l.from.rank+1]; y >= 0 {
				t := &q.wires[i]
				t.channelPath()[y-t.from.rank].from.seen = 2*int(l.from.target) + 1
			}
		}
	}
	if level%2 == 0 {
		r := &rows[level]
		for i := 0; i < r.slots; i++ {
			b := bits.TrailingZeros64(r.after[i] ^ r.after[i+1])
			l := f.rows[level/2-1].links[b]
			t := &q.wires[l.wire.track]
			t.channelPath()[index[level]-t.from.rank].from.seen = 2*i + 1
		}
	}
	q.cells[idx].seen = slot * 2
	for _, arm := range s.arms[:s.num] {
		w := q.wires[arm.wire]
		at := slot
		for d := level; d != arm.start; d -= arm.dir {
			if d%2 == 0 && (d < s.lo || d > s.hi) {
				continue
			}
			if rank := index[d]; d != level && rank >= 0 {
				w.channelPath()[rank-w.from.rank].from.seen = at * 2
			}
			at = int(s.steps[arm.first+(d-arm.start)*arm.dir-1][at])
		}
	}
	// Several wires may use the same free gap. Check the actual
	// permutation before accepting the combined move.
	t := q.cells[idx].parent

	// Sorting, local exchanges and the final crossing count all have
	// at most a quadratic cost in each strip.
	var work int64
	for _, r := range t.rows {
		work += int64(len(r.cells)*len(r.cells) + len(r.links)*len(r.links))
	}
	if err := p.guard.Add(work); err != nil {
		return nil, err
	}
	q.crossings = orderFan(t, &q.cells[idx])
	if frames {
		q.root.index(0, 1)
		var costs [16 * 16]int
		for i := range q.cells {
			c := &q.cells[i]
			for j := range c.rows {
				r := &c.rows[j]
				if len(r.cells) > 1 {
					if _, err := q.sift(r, costs[:]); err != nil {
						return nil, err
					}
				}
			}
		}
		q.crossings, _, _ = q.orderScore()
		if q.crossings <= p.crossings+1 {
			if err := q.relaxPaths(); err != nil {
				return nil, err
			}
		}
	}
	return q, nil
}

func orderFan(t, hub *cell) int {
	for _, r := range t.rows {
		xsort.StableFunc(r.cells, func(a, b *cell) int {
			if a.group != b.group {
				return a.group - b.group
			}
			return a.seen - b.seen
		})
		for j, v := range r.cells {
			v.seen = j
		}
	}
	// Wires sharing the center can exchange their suffixes. The
	// set of gaps stays fixed. Peel inwards in the order set by
	// the opposite endpoints so siblings never cross each other.
	for j := range t.rows {
		i := j
		if j >= hub.rank {
			i = len(t.rows) - 1 - (j - hub.rank)
		}
		r := &t.rows[i]
		var pos [fanWidth]int
		n := 0
		for k, v := range r.cells {
			if v.node != nil {
				continue
			}
			w := v.before[0].wire
			if w.from != hub && w.to != hub {
				continue
			}
			pos[n] = k
			n++
		}
		key := func(v *cell) int {
			if i < hub.rank {
				return v.before[0].from.seen
			}
			return v.after[0].to.seen
		}
		for j, x := range pos[:n] {
			v := r.cells[x]
			k := j
			for k > 0 && key(v) < key(r.cells[pos[k-1]]) {
				r.cells[pos[k]] = r.cells[pos[k-1]]
				k--
			}
			r.cells[pos[k]] = v
		}
		for _, k := range pos[:n] {
			r.cells[k].seen = k
		}
	}
	crossings := 0
	for _, r := range t.rows {
		for j, l := range r.links {
			for _, o := range r.links[:j] {
				if (o.from.seen-l.from.seen)*(o.to.seen-l.to.seen) < 0 {
					crossings++
				}
			}
		}
	}

	return crossings
}
