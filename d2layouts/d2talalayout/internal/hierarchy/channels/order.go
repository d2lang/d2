package channels

import (
	"cmp"
	"math"

	"github.com/d2lang/d2/internal/xsort"
)

// Give every port a coordinate in its parent's interval. Two wires that
// touch the same block can still cross inside it. Comparing their actual
// endpoints lets an outer sweep see how a nested row has been ordered.
func (v *cell) index(key, scale float64) {
	v.key, v.scale = key, scale
	for _, child := range v.loose {
		child.index(0, 1)
	}
	for i := range v.rows {
		v.rows[i].index(v)
	}
}

func (r *row) index(parent *cell) {
	if len(r.cells) == 0 {
		return
	}
	scale := parent.scale / float64(len(r.cells))
	for i, n := range r.cells {
		n.order = i
		n.index(parent.key+(float64(i)-float64(len(r.cells)-1)/2)*scale, scale)
	}
}

// A terminal directly on a frame can slide past a through port.
// framePorts assigns it a place in peer order after fitting the
// children. Splitting a rank to avoid this inversion only adds turns.
func freeFramePort(a, b *link) bool {
	return a.from == b.from && a.a != b.a && (a.a == a.from || b.a == a.from) ||
		a.to == b.to && a.b != b.b && (a.b == a.to || b.b == a.to)
}

// Rows up to this size share a single matrix of pair costs.
const maxCachedRow = 128

func (p *plan) orderScore() (int, int, float64) {
	crossings, shared := 0, 0
	span := 0.0
	for i := range p.cells {
		v := &p.cells[i]
		for _, r := range v.rows {
			for j, a := range r.links {
				x, y := a.startKey(), a.endKey()
				span += math.Abs(x - y)
				for _, b := range r.links[:j] {
					if (x-b.startKey())*(y-b.endKey()) < 0 && !freeFramePort(a, b) {
						crossings++
						if p.rowPorts && (a.wire.start == b.wire.start || a.wire.end == b.wire.end) {
							shared++
						} else if a.a.node != nil && a.b.node != nil || b.a.node != nil && b.b.node != nil {
							span += 1
						}
					}
				}
			}
		}
	}
	return crossings, shared, span
}

func (p *plan) order(short bool) error {
	p.root.index(0, 1)
	var rows []*row
	width := 0
	var links, members int64
	for i := range p.cells {
		members += int64(1 + len(p.cells[i].before) + len(p.cells[i].after))
		for j := range p.cells[i].rows {
			r := &p.cells[i].rows[j]
			if len(r.cells) > 1 {
				xsort.StableFunc(r.cells, func(a, b *cell) int { return a.group - b.group })
				r.index(&p.cells[i])
				rows = append(rows, r)
				if len(r.cells) <= maxCachedRow {
					width = max(width, len(r.cells))
				}
			}
			links += int64(len(r.links)) * int64(len(r.links))
		}
	}
	if len(rows) == 0 || len(rows) == 1 && !p.rowPorts && !p.dock && p.fanColumns(p.root).parallel() {
		return p.guard.Add(members)
	}
	// Only rows with three or more positions can separate the
	// neighbours of a fork with an unrelated member.
	if width >= 3 && p.pathOrder(rows) {
		return p.guard.Add(members)
	}
	if ok, err := p.spineOrder(rows); err != nil || ok {
		return err
	}
	best := make([]*cell, 0, len(p.cells)+p.slots)
	bestX, bestShared := math.MaxInt, 0
	bestSpan := math.Inf(1)
	attempts := 12
	if p.threshold > 0 {
		attempts = 8
	}
	if links > 50000 {
		attempts = 4
	}
	// Framed alternatives will also refit their boundary ports.
	// Two ordinary and two long-link sweeps suffice here.
	if short {
		attempts = 4
	}
	var small [16 * 16]int
	costs := small[:]
	if width*width > len(costs) {
		costs = make([]int, width*width)
	}
	// Joint relaxation helps on wide regular ranks. For a series
	// of individual frames stageOrder already considers their
	// internal arrangements together.
	const restarts = 2
	relax := p.slots == 0 && !p.rowPorts && p.threshold == 0 && len(p.wires) >= 10 && links <= 300000 && p.regularRanks()
	if relax {
		f := p.wires[0].from.parent
		relax = len(f.rows) == 2 || len(f.children) > len(f.rows)
	}
	for pass := 0; pass < attempts+restarts; pass++ {
		if pass >= attempts && (!relax || bestX < 2) {
			break
		}
		if err := p.guard.Add(links + members + int64(p.slots)); err != nil {
			return err
		}
		if pass > 0 {
			forward := pass%2 == 1
			// Sweep all the way across before scoring both sides of a
			// rank. Otherwise a long connection is held in place by the
			// next waypoint during every attempted adjacent swap.
			if pass >= attempts {
				if err := p.relaxRows(rows, pass-attempts); err != nil {
					return err
				}
			} else {
				for i := range rows {
					r := rows[i]
					if !forward {
						r = rows[len(rows)-1-i]
					}
					p.sweep(r, forward, pass)
				}
			}
			if pass >= 2 {
				for repeat := 0; repeat < 2; repeat++ {
					moved := false
					for i := range rows {
						r := rows[i]
						if forward {
							r = rows[len(rows)-1-i]
						}
						changed, err := p.sift(r, costs)
						if err != nil {
							return err
						}
						moved = moved || changed
					}
					if !moved {
						break
					}
				}
			}
		}
		crossings, shared, span := p.orderScore()
		progress := bestX-crossings > bestX/50
		// Fixed table rows can force a crossing. For the same total,
		// prefer crossings at a common terminal, where the two
		// paths are easier to follow, then minimize overall span.
		if crossings < bestX || crossings == bestX && (shared > bestShared || shared == bestShared && span < bestSpan-1e-9) {
			bestX, bestShared, bestSpan = crossings, shared, span
			best = best[:0]
			for _, r := range rows {
				best = append(best, r.cells...)
			}
		}
		// Stop after the two ordinary sweeps and two long-edge
		// sweeps on dense strips. The next step can change the
		// rank of an entire fan, resolving many pairs at once.
		if pass >= 4 && pass < attempts && bestX > 64 && links >= 2048 && !progress {
			attempts = pass + 1
		}
		if bestX == 0 && (pass >= 2 || p.threshold > 0) {
			break
		}
	}
	p.crossings = bestX
	for _, r := range rows {
		copy(r.cells, best)
		best = best[len(r.cells):]
	}
	p.root.index(0, 1)
	if bestX > 0 && (bestX <= 25 || len(rows) == 2) && links < 3000 {
		if err := p.refine(rows, bestShared); err != nil {
			return err
		}
	}
	if !p.horizontal {
		if p.orderSQLLeaves(rows) {
			p.root.index(0, 1)
		}
		if p.crossings <= 4 && len(p.cells)+len(p.wires)+p.slots <= 55 {
			return p.untangleTables(rows)
		}
	}
	return nil
}

// In vertical flow, references must turn around the side of a table.
// When the ranks are planar but turns cross at a table, neighbouring
// cells (including lanes) can sometimes swap without crossing any rank.
func (p *plan) untangleTables(rows []*row) error {
	var tables []*cell
	var work int64
	for i := range p.cells {
		v := &p.cells[i]
		d := len(v.before) + len(v.after)
		if d < 2 || v.node == nil || !v.node.IsTable() {
			continue
		}
		if d > 8 {
			return nil
		}
		tables = append(tables, v)
		work += int64(d * d * d * d)
	}
	if len(tables) == 0 {
		return nil
	}
	cost := func() int {
		penalty := 0
		for _, v := range tables {
			xsort.StableFunc(v.before, func(a, b *link) int { return cmp.Compare(a.startKey(), b.startKey()) })
			xsort.StableFunc(v.after, func(a, b *link) int { return cmp.Compare(a.endKey(), b.endKey()) })
			_, c := p.tableCuts(v)
			penalty += c
		}
		return penalty
	}
	crossings := func() int {
		count := 0
		for i := range p.cells {
			for _, r := range p.cells[i].rows {
				for j, a := range r.links {
					for _, b := range r.links[:j] {
						if (a.startKey()-b.startKey())*(a.endKey()-b.endKey()) < 0 {
							count++
						}
					}
				}
			}
		}
		return count
	}
	if err := p.guard.Add(work); err != nil {
		return err
	}
	const crossing = tableInversion - 4
	best := cost() + crossing*p.crossings
	initial := p.crossings
	for _, r := range rows {
		cells := r.cells
		for i := 1; i < len(cells); i++ {
			if best < crossing*(initial+1) {
				return nil
			}
			if err := p.guard.Add(work + int64(len(p.links))*int64(len(p.links))); err != nil {
				return err
			}
			a, b := cells[i-1], cells[i]
			if a.group != b.group {
				continue
			}
			cells[i-1], cells[i] = b, a
			r.index(a.parent)
			if x := crossings(); x <= best/crossing {
				if q := cost() + crossing*x; q < best {
					best, p.crossings = q, x
					continue
				}
			}
			cells[i-1], cells[i] = a, b
			r.index(a.parent)
		}
	}
	return nil
}

// Leaves pointing at different rows of a single table have equal
// barycenters. Break those ties by the row they need to reach. The
// outermost lane wraps the others and connects to the furthest row.
func (p *plan) orderSQLLeaves(rows []*row) bool {
	changed := false
	target := func(v *cell) (*cell, int) {
		if v.node == nil || len(v.before)+len(v.after) != 1 {
			return nil, 0
		}
		var peer *cell
		var l *link
		sign := 1
		if len(v.after) == 1 {
			l = v.after[0]
			peer = l.b
			sign = -1
		} else {
			l = v.before[0]
			peer = l.a
		}
		if peer.node == nil || !peer.node.IsTable() {
			return nil, 0
		}
		col := l.wire.column(peer)
		if col == nil {
			return nil, 0
		}
		if p.reverse {
			sign = -sign
		}
		return peer, sign * (*col)
	}
	for _, r := range rows {
		for i := 0; i < len(r.cells); {
			first, _ := target(r.cells[i])
			j := i + 1
			if first != nil {
				for j < len(r.cells) {
					if n, _ := target(r.cells[j]); n != first {
						break
					}
					j++
				}
			}
			if j > i+1 {
				xsort.StableFunc(r.cells[i:j], func(a, b *cell) int {
					_, x := target(a)
					_, y := target(b)
					return cmp.Compare(x, y)
				})
				changed = true
			}
			i = j
		}
	}
	return changed
}

// A barycenter sweep moves a whole set of equal-rank peers at once.
// Follow with local transpositions that weigh both adjacent channels.
func (p *plan) sweep(r *row, forward bool, pass int) {
	parent := r.cells[0].parent
	for _, v := range r.cells {
		var sum float64
		edges := v.before
		if !forward {
			edges = v.after
		}
		if len(edges) == 0 {
			v.target = v.key
			continue
		}
		for _, l := range edges {
			peer := l.b
			if forward {
				peer = l.a
			}
			if pass == 3 || pass == 4 {
				if forward {
					peer = l.wire.start
				} else {
					peer = l.wire.end
				}
			}
			// Try the last sweeps with a table treated as one
			// terminal. The full score still uses the actual row ports.
			key := peer.key
			if pass < 9 && forward && l.a == peer {
				key = l.startKey()
			}
			if pass < 9 && !forward && l.b == peer {
				key = l.endKey()
			}
			sum += key
		}
		v.target = sum / float64(len(edges))
	}
	xsort.Func(r.cells, func(a, b *cell) int {
		if a.group != b.group {
			return a.group - b.group
		}
		if d := cmp.Compare(a.target, b.target); d != 0 {
			return d
		}
		if pass == 5 || pass == 6 || pass == 9 {
			return b.order - a.order
		}
		return a.order - b.order
	})
	for i, v := range r.cells {
		if v.order != i {
			r.index(parent)
			break
		}
	}
}

// Sift each vertex over its peers. Only compare pairs traversing the
// same channel. Two links leaving a child at different enclosing levels
// never share a strip, even though both contribute to the barycenter.
func (p *plan) sift(r *row, costs []int) (bool, error) {
	// Moving one cell compares its connections with every peer's.
	// Endpoints on the opposite rows do not move during this sift.
	// Read their projected keys once and charge all pairs up front.
	var before, after int64
	for _, v := range r.cells {
		before += int64(len(v.before))
		after += int64(len(v.after))
		for _, l := range v.before {
			l.peerKey = l.startKey()
		}
		for _, l := range v.after {
			l.peerKey = l.endKey()
		}
	}
	if err := p.guard.Add(before*before + after*after + int64(len(r.cells))*int64(len(r.cells))); err != nil {
		return false, err
	}
	// A row visit compares most pairs twice, and may revisit the
	// same cell after moving it. Cache the two symmetric costs for
	// small rows. The neighbors stay fixed throughout this sift.
	n := len(r.cells)
	if n == 2 {
		a, b := r.cells[0], r.cells[1]
		if a.group != b.group || swapCost(a, b) <= 0 {
			return false, nil
		}
		r.cells[0], r.cells[1] = b, a
		r.index(a.parent)
		return true, nil
	}
	cache := n <= maxCachedRow && n*n <= len(costs)
	if cache {
		for i, u := range r.cells {
			for j, v := range r.cells[:i] {
				d := swapCost(u, v)
				costs[i*n+j], costs[j*n+i] = d, -d
			}
		}
	}
	moved := false
	for i, u := range r.cells {
		best, slot := 0, i
		for _, step := range [2]int{-1, 1} {
			score := 0
			for j := i + step; j >= 0 && j < len(r.cells); j += step {
				v := r.cells[j]
				if u.group != v.group {
					break
				}
				if cache {
					score += step * costs[u.order*n+v.order]
				} else {
					score += step * swapCost(u, v)
				}
				if score > best {
					best = score
					slot = j
				}
			}
		}
		if slot != i {
			moved = true
			if slot < i {
				copy(r.cells[slot+1:i+1], r.cells[slot:i])
			} else {
				copy(r.cells[i:slot], r.cells[i+1:slot+1])
			}
			r.cells[slot] = u
		}
	}
	if moved {
		r.index(r.cells[0].parent)
	}
	return moved, nil
}

func swapCost(u, v *cell) int {
	return channelCost(u.before, v.before) + channelCost(u.after, v.after)
}

func channelCost(ls, rs []*link) int {
	d := 0
	for _, a := range ls {
		x := a.peerKey
		for _, b := range rs {
			if a.channel == b.channel {
				if y := b.peerKey; x > y {
					d++
				} else if x < y {
					d--
				}
			}
		}
	}
	return d
}

// Paths with a common terminal can exchange their first few through
// lanes. All the other paths see exactly the same set of segments. Only
// the channel at the exchange changes, removing at least one inversion.
func (p *plan) untwist() error {
	if p.crossings == 0 || p.slots < 2 || p.rowPorts || len(p.links) > 768 {
		return nil
	}
	for i := range p.cells {
		c := &p.cells[i]
		if err := p.untwistFace(c, c.before, true); err != nil {
			return err
		}
		if err := p.untwistFace(c, c.after, false); err != nil {
			return err
		}
	}
	return nil
}

func (p *plan) untwistFace(host *cell, face []*link, incoming bool) error {
	if len(face) < 2 {
		return nil
	}
	attached := func(w *wire) bool {
		if incoming {
			return w.end == host
		}
		return w.start == host
	}
	for j, l := range face {
		a := l.wire
		if len(a.path) < 2 || !attached(a) {
			continue
		}
		if err := p.guard.Add(int64(len(a.path) * j)); err != nil {
			return err
		}
		for _, other := range face[:j] {
			if attached(other.wire) {
				exchangeLanes(a, other.wire, incoming)
			}
		}
	}
	return nil
}

// Walk away from the shared terminal. Beyond the first different
// rank or frame, exchanging lanes could break a container boundary.
func exchangeLanes(a, b *wire, incoming bool) {
	for d := 1; d < min(len(a.path), len(b.path)); d++ {
		l, r := a.path[d], b.path[d]
		if incoming {
			l, r = a.path[len(a.path)-d-1], b.path[len(b.path)-d-1]
		}
		if l.from.parent != r.from.parent || l.from.rank != r.from.rank || len(l.from.parent.spine) > 0 {
			return
		}
		u, v := l.a, r.a
		if incoming {
			u, v = l.b, r.b
		}
		if u.parent != v.parent || u.rank != v.rank || u.group != v.group {
			return
		}
		if (l.startKey()-r.startKey())*(l.endKey()-r.endKey()) >= 0 {
			continue
		}
		for k := 1; k <= d; k++ {
			u, v := a.path[k].a, b.path[k].a
			if incoming {
				u, v = a.path[len(a.path)-k].a, b.path[len(b.path)-k].a
			}
			row := u.parent.rows[u.rank].cells
			row[u.order], row[v.order] = v, u
			u.key, v.key = v.key, u.key
			u.order, v.order = v.order, u.order
		}
		return
	}
}

// A chain can turn back on itself at a source or sink. Following
// the undirected path puts each pair of neighbours side by side,
// with no crossings and no need for barycenter sweeps.
func (p *plan) pathOrder(rows []*row) bool {
	vertices := p.root.children
	if p.slots != 0 || p.rowPorts || p.dock || len(vertices)+1 != len(p.cells) || len(p.wires)+1 != len(vertices) {
		return false
	}
	var v, prev *cell
	for _, c := range vertices {
		degree := len(c.before) + len(c.after)
		if degree == 0 || degree > 2 {
			return false
		}
		if degree == 1 && v == nil {
			v = c
		}
	}
	n := 0
	for ; v != nil && n < len(vertices); n++ {
		v.target = float64(n)
		var next *cell
		for _, l := range v.before {
			if l.a != prev {
				next = l.a
			}
		}
		for _, l := range v.after {
			if l.b != prev {
				next = l.b
			}
		}
		prev, v = v, next
	}
	// A disconnected cycle also passes the degree check above.
	if v != nil || n != len(vertices) {
		return false
	}
	for _, r := range rows {
		xsort.Func(r.cells, func(a, b *cell) int { return cmp.Compare(a.target, b.target) })
	}
	p.root.index(0, 1)
	return true
}
