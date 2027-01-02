package channels

import (
	"cmp"
	"math"
	"slices"

	"github.com/d2lang/d2/internal/xsort"
)

// An explicitly written chain with feedback arrows often reads
// better as a single row. Keep it when the return links fit on
// either side without crossing. Otherwise fall back to the cycle
// break chosen by the ranker.
func (p *plan) tryPrimaryPath() (bool, error) {
	f := p.root
	n := len(f.children)
	if n < 4 || n > 128 || n+1 != len(p.cells) || len(f.edges) < n || len(f.edges) > 2*n || n == len(f.rows) || p.dock {
		return false, nil
	}
	for i, v := range f.children[1:] {
		connected := false
		for _, e := range v.in {
			if e.from == f.children[i] && e.edge.IsDirected() {
				connected = true
				break
			}
		}
		if !connected {
			return false, nil
		}
	}
	ranks := make([]int, n+1)
	for i, v := range f.children {
		v.seen = i + 1
		ranks[i+1] = i
	}
	q := p.stagger(nil, f, n, ranks)
	q.chain = true
	if ok, err := q.arrange(false); !ok || err != nil || q.crossings > 0 {
		return false, err
	}
	*p = *q
	return true, nil
}

// An arc runs beside the backbone of a chain. Even positions are
// ranks. Odd positions are switches from one side of the chain to the
// other in the gap between two consecutive ranks.
type spineArc struct {
	start, end, side int
	path             []*link
}

func (a spineArc) interleaves(b spineArc) bool {
	return a.start < b.start && b.start < a.end && a.end < b.end ||
		b.start < a.start && a.start < b.end && b.end < a.end
}

func insideFirst(a, b spineArc) int {
	if a.start != b.start {
		return b.start - a.start
	}
	return a.end - b.end
}

// For a single chain a long link only needs to choose a side of the
// chain. Two such links must cross exactly when their endpoints alternate
// and both take the same side. Keep nested intervals inside one another
// and solve the smaller problem before expanding the intermediate ranks.
func (p *plan) spineOrder(rows []*row) (bool, error) {
	if p.rowPorts || p.slots < 5 || len(rows) < 2 {
		return false, nil
	}
	f := rows[0].cells[0].parent
	if len(f.rows) < 4 || len(f.rows) != len(f.children) || !p.chain && p.feedback() > 0 {
		return false, nil
	}
	paired := false
	for _, r := range rows {
		if v := r.cells[0].parent; v != f {
			if len(r.cells) != 2 || len(v.rows) != 1 || len(v.edges) != 0 || v.parent != f || len(v.loose) > 0 {
				return false, nil
			}
			paired = true
			continue
		}
		count := 0
		for _, v := range r.cells {
			if v.node != nil {
				count++
			}
		}
		if count != 1 {
			return false, nil
		}
	}
	var arcs []spineArc
	consecutive := make([]int, len(f.rows))
	for i := range p.wires {
		w := &p.wires[i]
		if w.from.parent != f {
			if len(w.path) > 1 {
				return false, nil
			}
			continue
		}
		if len(w.path) != w.to.rank-w.from.rank || w.leave != nil || w.enter != nil {
			return false, nil
		}
		if len(w.path) > 1 {
			arcs = append(arcs, spineArc{2 * w.from.rank, 2 * w.to.rank, 0, w.path[1:]})
		} else {
			consecutive[w.from.rank]++
		}
	}
	if len(arcs) < 2 || len(arcs) > 512 {
		return false, nil
	}
	// In a chain of frames the two orders per frame are sufficient
	// only for pairs of terminals. With fewer than two arcs per rank
	// the nearby links dominate, so leave those to the ordinary sweeps.
	if paired && (len(arcs) < 2*len(f.rows) || len(f.edges) != len(p.wires)) {
		return false, nil
	}
	// Place the innermost links first, breaking ties in input order.
	xsort.StableFunc(arcs, insideFirst)
	conflicts := make([][]int, len(arcs))
	disjoint := !paired
	for i, a := range arcs {
		if err := p.guard.Add(int64(i)); err != nil {
			return false, err
		}
		for j, b := range arcs[:i] {
			if a.start < b.end && b.start < a.end {
				disjoint = false
			}
			if a.interleaves(b) {
				conflicts[i] = append(conflicts[i], j)
				conflicts[j] = append(conflicts[j], i)
			}
		}
	}
	var bias []int
	if paired {
		if err := p.guard.Add(2 * int64(len(arcs)) * int64(len(f.edges))); err != nil {
			return false, err
		}
		bias = make([]int, len(arcs))
		for i, a := range arcs {
			bias[i] = a.sideBias()
		}
	}
	var err error
	best := 0
	if disjoint {
		// Non-overlapping bypasses can share one rail. Alternating
		// sides would widen the entire chain for no benefit.
		for i := range arcs {
			arcs[i].side = 1
		}
	} else {
		best, err = p.chooseSides(arcs, conflicts, bias, len(f.rows))
		if err != nil {
			return false, err
		}
	}
	if !paired && best > 0 && len(arcs) <= 32 {
		arcs, best, err = p.assignSpine(arcs, conflicts, consecutive, best)
		if err != nil {
			return false, err
		}
		xsort.StableFunc(arcs, insideFirst)
	}
	// A single switch across the chain may replace several crossings
	// elsewhere. Only consider switches that improve the total.
	if !paired && best > 1 && p.slots*len(arcs) < 1<<20 {
		n := len(arcs)
		for _, a := range arcs {
			if a.end%2 == 1 {
				consecutive[a.end/2] = math.MaxInt
			}
		}
		for i := 0; i < n; i++ {
			a := arcs[i]
			if len(a.path) < 2 {
				continue
			}
			if err := p.guard.Add(int64(len(arcs)) * int64(len(a.path)*4+1)); err != nil {
				return false, err
			}
			count := func(b spineArc) int {
				cost := 0
				for j, c := range arcs {
					if i != j && c.side == b.side && b.interleaves(c) {
						cost++
					}
				}
				return cost
			}
			current := count(a)
			if current < 2 {
				continue
			}
			next := current
			var l, r spineArc
			for k, v := range a.path[1:] {
				gap := v.from.rank - 1
				if consecutive[gap] >= next {
					continue
				}
				for _, side := range [...]int{-1, 1} {
					left := spineArc{a.start, 2*gap + 1, side, a.path[:k+1]}
					right := spineArc{2*gap + 1, a.end, -side, a.path[k+1:]}
					if score := consecutive[gap] + count(left) + count(right); score < next {
						next, l, r = score, left, right
					}
				}
			}
			if next < current {
				consecutive[l.end/2] = math.MaxInt
				arcs[i] = l
				arcs = append(arcs, r)
				best += next - current
			}
		}
		xsort.StableFunc(arcs, insideFirst)
	}
	for i, a := range arcs {
		for _, l := range a.path {
			l.from.group = a.side * (i + 1)
		}
	}
	for _, r := range rows {
		if r.cells[0].parent != f {
			continue
		}
		for _, v := range r.cells {
			if v.node != nil {
				v.group = 0
			}
		}
		xsort.StableFunc(r.cells, func(a, b *cell) int { return a.group - b.group })
	}
	f.spine = arcs
	p.root.index(0, 1)
	p.crossings = best
	if paired {
		return true, p.orientChain(f)
	}
	return true, nil
}

// A departure on the left of a frame crosses each direct connection
// to its right if the arc goes right. An arrival has the same cost
// at the other end. A positive bias favors the left of the chain.
func (a spineArc) sideBias() int {
	w := a.path[0].wire
	bias := 0
	for _, l := range w.from.after {
		if len(l.wire.path) == 1 {
			bias += cmp.Compare(l.startKey(), w.start.key)
		}
	}
	for _, l := range w.to.before {
		if len(l.wire.path) == 1 {
			bias += cmp.Compare(l.endKey(), w.end.key)
		}
	}
	return bias
}

// Group chords of similar slope together on an evenly spaced circle,
// then transfer a chord when it removes more intersections than it
// creates. Rotate the initial split to escape local minima.
func (p *plan) chooseSides(arcs []spineArc, conflicts [][]int, bias []int, n int) (int, error) {
	best := math.MaxInt
	side := make([]int, len(arcs))
	saved := make([]int, len(arcs))
	for attempt := 0; attempt < min(n, 12) && best > 0; attempt++ {
		for i, w := range arcs {
			side[i] = 1
			if ((w.start+w.end)/2+attempt*n/min(n, 12))%n < n/2 {
				side[i] = -1
			}
		}
		for sweep := 0; sweep < 8; sweep++ {
			changed := false
			score := 0
			for i, adj := range conflicts {
				if err := p.guard.Add(int64(len(adj) + 1)); err != nil {
					return 0, err
				}
				cost := 0
				for _, j := range adj {
					if side[i] == side[j] {
						cost++
					}
				}
				tilt := 0
				if bias != nil {
					tilt = bias[i] * side[i]
				}
				if cost*2+tilt > len(adj) && sweep < 7 {
					side[i] = -side[i]
					changed = true
				}
				score += cost + 2*max(tilt, 0)
			}
			if !changed {
				if score/2 < best {
					best = score / 2
					copy(saved, side)
				}
				break
			}
		}
	}
	for i := range arcs {
		arcs[i].side = saved[i]
	}
	return best, nil
}

// A row of terminals inside one frame may face either way. Flipping
// it only changes the two adjacent strips. Minimize their crossings
// together so two neighboring frames can turn in the same pass.
func (p *plan) orientChain(f *cell) error {
	prev := make([][2]int, len(f.rows)-1)
	var costs [2]int
	for i, r := range f.rows[:len(prev)] {
		n := int64(len(r.links))
		if err := p.guard.Add(4 * n * n); err != nil {
			return err
		}
		var add [2][2]int
		for j, a := range r.links {
			for _, b := range r.links[:j] {
				z := (a.startKey() - b.startKey()) * (a.endKey() - b.endKey())
				if z == 0 {
					continue
				}
				for u := range 2 {
					for v := range 2 {
						cross := z < 0
						if u != 0 && a.from == b.from {
							cross = !cross
						}
						if v != 0 && a.to == b.to {
							cross = !cross
						}
						if cross {
							add[u][v]++
						}
					}
				}
			}
		}
		old := costs
		for v := range 2 {
			costs[v] = old[0] + add[0][v]
			if q := old[1] + add[1][v]; q < costs[v] {
				costs[v], prev[i][v] = q, 1
			}
		}
	}
	state := 0
	if costs[1] < costs[0] {
		state = 1
	}
	p.crossings = costs[state]
	for i := len(prev); i >= 0; i-- {
		if state == 1 {
			for _, v := range f.rows[i].cells {
				if len(v.rows) == 1 {
					slices.Reverse(v.rows[0].cells)
				}
			}
		}
		if i > 0 {
			state = prev[i-1][state]
		}
	}
	p.root.index(0, 1)
	return nil
}

// Color the busiest arcs first. A chord with three or fewer
// conflicts can always be drawn directly with at most one crossing.
// For busier chords, reserve the cost of crossing the backbone and
// choose the gap only after the other arcs have taken their sides.
func (p *plan) assignSpine(arcs []spineArc, conflicts [][]int, consecutive []int, best int) ([]spineArc, int, error) {
	order := make([]int, 0, len(arcs))
	trial := make([]spineArc, len(arcs), len(arcs)+2)
	copy(trial, arcs)
	for i, list := range conflicts {
		if len(list) > 0 {
			order = append(order, i)
			trial[i].side = 0
		}
	}
	xsort.StableFunc(order, func(a, b int) int { return len(conflicts[b]) - len(conflicts[a]) })
	work := 12000
	if best <= 6 {
		work = 100000
	}
	budget := work
	var pending [2]int
	var place func(int, int)
	place = func(n, cost int) {
		if n == 0 {
			best = cost
			arcs = append(arcs[:0], trial...)
			return
		}
		i := pending[n-1]
		a := trial[i]
		for k, v := range a.path[1:] {
			gap := v.from.rank - 1
			budget--
			if budget <= 0 {
				break
			}
			if consecutive[gap] > best-cost {
				continue
			}
			for _, side := range [...]int{-1, 1} {
				l := spineArc{a.start, 2*gap + 1, side, a.path[:k+1]}
				r := spineArc{2*gap + 1, a.end, -side, a.path[k+1:]}
				score := cost + consecutive[gap] - 1
				budget -= len(trial)
				for _, other := range trial {
					if other.side == side && l.interleaves(other) || other.side == -side && r.interleaves(other) {
						score++
					}
				}
				if score >= best {
					continue
				}
				prev := consecutive[gap]
				consecutive[gap] = math.MaxInt
				trial[i] = l
				trial = append(trial, r)
				place(n-1, score)
				trial = trial[:len(trial)-1]
				trial[i] = a
				consecutive[gap] = prev
			}
		}
	}
	var assign func(int, int, int)
	assign = func(k, n, cost int) {
		if budget <= 0 || cost >= best {
			return
		}
		if k == len(order) {
			place(n, cost)
			return
		}
		u := order[k]
		budget -= 1 + len(conflicts[u])
		l, r := 0, 0
		for _, v := range conflicts[u] {
			if trial[v].side < 0 {
				l++
			} else if trial[v].side > 0 {
				r++
			}
		}
		first := -1
		if l > r {
			first = 1
			l, r = r, l
		}
		trial[u].side = first
		assign(k+1, n, cost+l)
		if k > n {
			trial[u].side = -first
			assign(k+1, n, cost+r)
		}
		trial[u].side = 0
		if best <= 6 && n < len(pending) && len(conflicts[u]) >= 4 && len(trial[u].path) > 1 {
			pending[n] = u
			assign(k+1, n+1, cost+1)
		}
	}
	assign(0, 0, 0)
	return arcs, best, p.guard.Add(int64(work - budget))
}

func (f *cell) alignSpine() {
	for _, r := range f.rows {
		for _, c := range r.cells {
			if c.node != nil {
				c.x = 0
			}
		}
	}
	for _, w := range f.spine {
		reach := 0.
		direction := w.side
		for _, l := range w.path {
			v := l.from
			r := &f.rows[v.rank]
			prev := r.cells[v.order-direction]
			reach = max(reach, math.Abs(prev.x)+(prev.w+v.w)/2+20+prev.left+prev.right+v.left+v.right)
		}
		for _, l := range w.path {
			l.from.x = float64(direction) * math.Ceil(reach)
		}
	}
}
