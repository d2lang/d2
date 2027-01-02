package channels

import "github.com/d2lang/d2/internal/xsort"

// When two branches need to pass one another, an extra rank lets one
// branch turn off before the other. Rank only the affected terminals.
// Never invert an edge or change the level of an independent frame.
func (p *plan) splitRank(search *fanSearch) error {
	size := len(p.cells) + len(p.wires) + p.slots
	if size > 2200 || p.regularRanks() {
		return nil
	}
	dense := p.crossings > 8 && p.denseEnds()
	if !dense && (p.crossings > 40 || size > 300) {
		return nil
	}
	if err := p.guard.Add(int64(size) * int64(size)); err != nil {
		return err
	}
	for i := range p.cells {
		p.cells[i].seen = i
	}
	pressure := make([]int, len(p.cells))
	for i := range p.cells {
		for _, r := range p.cells[i].rows {
			for j, a := range r.links {
				for _, b := range r.links[:j] {
					if (a.startKey()-b.startKey())*(a.endKey()-b.endKey()) >= 0 {
						continue
					}
					for _, ends := range [][2]*cell{{a.wire.start, b.wire.start}, {a.wire.end, b.wire.end}} {
						for i, c := range ends {
							for v := c; v.parent != nil && !v.encloses(ends[1-i]); v = v.parent {
								pressure[v.seen]++
							}
						}
					}
				}
			}
		}
	}
	type move struct {
		v              *cell
		post, terminal bool
		score          int
	}
	var moves []move
	for i := range p.cells {
		v := &p.cells[i]
		if v.parent == nil || pressure[i] == 0 && size > 48 && !(v.fanIn() && len(v.after) == 0 && v.parent == p.root) {
			continue
		}
		peers := v.parent.rows[v.rank].cells
		if dense && (!v.canSplitTerminal() || v.parallelFrames(peers)) {
			continue
		}
		in, out, n, leaves := 0, 0, 0, 0
		var first *cell
		shared := false
		for _, u := range peers {
			if u.node == nil {
				continue
			}
			if first == nil {
				first = u
			}
			n++
			if u != v && pressure[u.seen] > 0 {
				shared = true
			}
			if len(u.before)+len(u.after) == 1 && u != v {
				leaves++
			}
			in += len(u.before)
			out += len(u.after)
		}
		if n < 2 || n == 2 && v != first && (pressure[first.seen] > 0 || size <= 48) {
			continue
		}
		sink := n == 2 && out == 0 && len(v.before) >= 2 && len(p.root.rows) >= 4
		for _, post := range []bool{true, false} {
			extra := in - len(v.before) + len(v.after)
			if post {
				extra = out - len(v.after) + len(v.before)
			}
			if dense {
				// Give high-degree terminals their own row first. Only the last
				// two peers need both alternatives to cover both orderings.
				if n > 2 && post != (len(v.in) > 0 || v.fanIn()) {
					continue
				}
				moves = append(moves, move{v: v, post: post, score: pressure[i] - extra, terminal: sink})
				continue
			}
			score := min(100, pressure[i]*100/(len(v.before)+len(v.after)+1)) - extra*4
			// A frame with several entries and exits can release a
			// whole bundle by changing rows. Count its crossing pairs
			// together instead of averaging them over every terminal.
			if len(v.children) > 0 && len(v.in) > 1 && len(v.out) > 1 {
				score += min(100, 20*pressure[i])
			}
			if shared {
				score += 30
			}
			if leaves == n-1 && leaves > 1 && len(v.before)*len(v.after) > 0 {
				score += 100
			}
			if len(v.before) == 0 || len(v.after) == 0 {
				score += 16
			}
			if len(v.before)+len(v.after) < 2 {
				score -= 80
			}
			if post && len(v.before) >= len(v.after) || !post && len(v.before) < len(v.after) {
				score += 12
			}
			// An outer collector with several peers can open a
			// corridor for every one of its inputs by moving down.
			// On small compound graphs try this before local swaps.
			if post && n >= 3 && v.parent == p.root && len(v.after) == 0 && v.fanIn() &&
				len(p.root.children)+1 < len(p.cells) && size <= 110 {
				score = 300 + len(v.before)
			}
			// Of two sources, put the wider fan first. Its arms can
			// then leave on both sides of the other source.
			source := v.parent == p.root && n == 2 && in == 0 && out >= 4 && post == (len(v.after)*2 < out)
			if source {
				score = 250
			}
			// Splitting a frame that mixes multiple inputs and
			// forwards several outputs can clear two gaps at once.
			if len(v.children) > 0 && post && len(v.before) > 1 && len(v.after) > 2 && n >= 3 {
				score += 160
			}
			moves = append(moves, move{v: v, post: post, score: score, terminal: source || sink})
		}
	}
	xsort.StableFunc(moves, func(a, b move) int { return b.score - a.score })
	attempts := min(9, max(1, 330/size))
	if dense {
		attempts = min(4, max(1, 420/size))
	} else if p.canRefitFans() {
		attempts = min(3, attempts)
	} else if p.hasBidirectionalEdges() && len(p.root.children)+1 < len(p.cells) && size <= 200 {
		attempts = max(3, attempts)
	} else if p.crossings == 1 && size <= 96 {
		attempts = max(6, attempts)
	}
	best := p
	spare := search.spare
	ranks := make([]int, len(p.cells))
	// A full sweep over the candidates revisits every rank. Once we
	// improve a large or sparse directed graph, prefer to keep the
	// order stable. Dense terminals can benefit from a paired split.
	stopOnGain := !p.hasBidirectionalEdges() && (len(p.wires) < len(p.cells)-3 || size >= 43 && p.weak != balanceArrows)
	// Most splits can be judged by ordering the new ranks alone.
	// Reinsert the fan on a close trial if the split opened room
	// to thread an entire bundle around the moved terminal.
	refit := p.singleScope() || p.crossings < 8 && p.feedback() > 0
	// Reassigning fans after a split can put otherwise identical
	// parallel branches on different levels.
	parallel := p.parallelBranches()
	var local fanSearch
	for i, m := range moves {
		if i >= attempts || best.crossings == 0 {
			break
		}
		if !dense && best != p && !(p.crossings <= 3 && len(p.root.children)+1 < len(p.cells)) && (stopOnGain || p.crossings > 8 && best.crossings+2 <= p.crossings) {
			break
		}
		for _, x := range m.v.parent.children {
			ranks[x.seen] = x.rank
			if x.rank > m.v.rank || x.rank == m.v.rank && (x == m.v) == m.post {
				ranks[x.seen]++
			}
		}
		q := p.stagger(spare, m.v.parent, len(m.v.parent.rows)+1, ranks)
		spare = q
		q.threshold = best.crossings
		ok, err := q.arrange(false)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		relay := len(m.v.before) > 1 && len(m.v.after) > 2 && m.post
		tryTerminal := m.terminal && p.crossings <= 16
		tryRoot := (refit || relay) && m.v.parent == p.root
		if !parallel && q.crossings <= p.crossings+4 && (tryTerminal || tryRoot) {
			if err := q.refitFans(&local, false); err != nil {
				return err
			}
			if err := q.refitFrames(&local, false); err != nil {
				return err
			}
			if m.terminal && q.crossings >= best.crossings {
				if err := q.refitFrames(&local, true); err != nil {
					return err
				}
			}
		}
		if q.slots-p.slots > 8+3*(p.crossings-q.crossings) {
			continue
		}
		if q.crossings < best.crossings || q.crossings == best.crossings && q.slots < best.slots {
			spare = nil
			if best != p {
				spare = best
			}
			best = q
		}
	}
	search.spare = spare
	*p = *best
	return nil
}

// Do not peel a single frame out of a regular fan-in. Leaving its
// peers aligned lets the hub use the gap between the middle frames.
// The individual terminals in the hub can still change ranks.
func (v *cell) parallelFrames(peers []*cell) bool {
	if len(v.children) == 0 || len(peers) < 3 || len(v.before) > 0 || len(v.after) < 2 {
		return false
	}
	hub := v.after[0].to
	for _, u := range peers {
		if len(u.children) == 0 || len(u.before) > 0 || len(u.after) != len(v.after) {
			return false
		}
		for _, l := range u.after {
			if l.to != hub {
				return false
			}
		}
	}
	return true
}

// A large collector can forward a merged result while still behaving
// like a sink. Count actual links here, including those crossing a frame.
func (v *cell) collector() bool {
	return len(v.children) == 0 && v.parent != nil && v.parent.node == nil &&
		len(v.before) > 6 && len(v.after) <= len(v.before)/2
}

// A terminal inside a frame can have a large external fan with no
// corresponding edges between its local siblings.
func (v *cell) heavyTerminal() bool {
	if len(v.children) > 0 || v.collector() {
		return true
	}
	if v.parent == nil || v.parent.node == nil {
		return false
	}
	return v.fanIn() && len(v.in) == 0 ||
		len(v.after) > 3 && len(v.before) <= 1 && len(v.out) == 0
}

func (v *cell) fanIn() bool {
	return len(v.before) > 3 && len(v.after) <= 1
}

// Keep intermediate stages in alignment. A frame forwarding one
// result and a large collector are the two exceptions.
func (v *cell) canSplitTerminal() bool {
	if len(v.in) == 0 || len(v.out) == 0 {
		return v.heavyTerminal()
	}
	return v.collector() || len(v.children) > 0 && len(v.after) <= 1
}

// Only pay for extra rank trials on a dense drawing when two
// terminals compete for the same row. A single peripheral leaf
// alongside a collector is cheap to move out of its way.
func (v *cell) competesWith(u *cell) bool {
	if v.collector() && len(u.after) == 0 && len(u.before) == 1 {
		return true
	}
	if len(v.children) == 0 {
		return len(u.children) == 0 && u.heavyTerminal()
	}
	if v.fanIn() && u.fanIn() {
		return true
	}
	return len(u.children) > 0 &&
		(len(v.in) > 3 && len(v.out) == 0 || len(v.out) > 3 && len(v.in) == 0)
}

func (p *plan) denseEnds() bool {
	for i := range p.cells {
		v := &p.cells[i]
		if v.parent == nil || !v.heavyTerminal() {
			continue
		}
		for _, u := range v.parent.rows[v.rank].cells {
			if u != v && u.node != nil && v.competesWith(u) {
				return true
			}
		}
	}
	return false
}

// Preserve explicit stages and regular grids. A crossing saved by
// splitting a parallel handoff would destroy the column alignment.
func (p *plan) regularRanks() bool {
	f := p.wires[0].from.parent
	if len(f.edges) != len(p.wires) {
		return false
	}
	if len(f.children) == len(f.rows) {
		for _, v := range f.children {
			if len(v.children) == 0 {
				return false
			}
			// Nested groups within one stage may need to split across
			// two rows so they can feed both sides of the next stage.
			if len(v.children) > 1 {
				for _, u := range v.children {
					if len(u.children) > 0 {
						return false
					}
				}
			}
		}
		return true
	}
	if p.slots != 0 {
		return false
	}
	for _, r := range f.rows {
		if len(r.cells) != len(f.rows[0].cells) {
			return false
		}
	}
	return true
}

// Rebuild just the selected ranks. Keep the winning order intact
// and reuse the other plan's storage on the next attempt.
func (p *plan) stagger(q *plan, f *cell, height int, ranks []int) *plan {
	if q == nil {
		trial := p.alternative(asWritten)
		trial.allocate(len(p.cells), len(p.wires))
		q = &trial
	}
	q.slots, q.crossings, q.threshold = 0, 0, 0
	q.weak, q.rowPorts, q.chain = asWritten, false, false
	q.root = &q.cells[0]
	for i := range p.cells {
		x, y := &p.cells[i], &q.cells[i]
		*y = cell{rows: y.rows, children: y.children[:0], before: y.before[:0], after: y.after[:0]}
		y.node, y.first, y.last, y.rank, y.depth = x.node, x.first, x.last, x.rank, x.depth
		// The orientation is final. These immutable lists are only
		// used for degree counts after ranking. Rebuild the geometric
		// links (before and after) from the new wires in arrange.
		y.in, y.out, y.edges = x.in, x.out, x.edges
		if len(x.children) > 0 {
			levels := len(x.rows)
			if x == f {
				levels = height
			}
			y.rows = storage(y.rows, levels)
			for j := range y.rows {
				r := &y.rows[j]
				*r = row{cells: r.cells[:0], links: r.links[:0]}
			}
		}
	}
	for i := 1; i < len(p.cells); i++ {
		x, y := &p.cells[i], &q.cells[i]
		parent := &q.cells[x.parent.seen]
		y.parent = parent
		parent.children = append(parent.children, y)
		if x.parent == f {
			y.rank = ranks[i]
		}
		parent.rows[y.rank].add(y)
	}
	for i, w := range p.wires {
		a := &q.wires[i]
		*a = w
		a.start, a.end = &q.cells[w.start.seen], &q.cells[w.end.seen]
		a.from, a.to = &q.cells[w.from.seen], &q.cells[w.to.seen]
		a.path = nil
	}
	return q
}
