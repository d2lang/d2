package channels

import "github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"

// The first and last ranks each have an unused face. An edge can leave
// from the back of a node and rejoin the channel through a gap between
// its siblings. This avoids crossing an entire fan to reach a distant
// peer, without moving either node out of its rank.
type outerArc struct {
	link           *link
	x              float64 // center of the gap
	gain, lo, next int
}

func (p *plan) outerTracks(f *cell) error {
	// Both ends must still have free ports. Keep bypass lanes, nested
	// frames and table rows in the ordinary channels.
	if f != p.root || f.node != nil || p.slots != 0 || p.crossings < 3 || p.rowPorts || len(f.rows) < 3 || !p.regularRanks() {
		return nil
	}
	if err := p.outerRank(&f.rows[0], f.rows[0].links, false); err != nil {
		return err
	}
	last := len(f.rows) - 1
	return p.outerRank(&f.rows[last], f.rows[last-1].links, true)
}

func (p *plan) outerRank(r *row, links []*link, incoming bool) error {
	r.perimeter = false
	// Both the maximum number of options and the total gain fit in
	// int16. There are at most 63 gaps and 160 wires, with one arc
	// per node and at most 159 crossings saved per arc.
	if len(r.cells) < 3 || len(r.cells) > 64 || len(links) > 160 {
		return nil
	}
	for _, u := range r.cells {
		if !u.sideOK() || u.top != 0 || u.bottom != 0 || u.node.IsTable() || u.labeledBefore || u.labeledAfter {
			return nil
		}
	}
	for _, l := range links {
		if l.from != l.a || l.to != l.b || l.wire.pitch != 0 {
			return nil
		}
	}
	if err := p.guard.Add(int64(len(links)) * int64(len(links)+2*len(r.cells))); err != nil {
		return err
	}

	// Even positions are nodes, odd positions are gaps. Group possible
	// arcs by rightmost position. Index zero stands for an unused position.
	n := 2 * len(r.cells)
	heads := make([]int, n)
	choices := []outerArc{{}}
	delta := make([]int, len(r.cells))
	ends := func(l *link) (*cell, *cell) {
		if incoming {
			return l.b, l.a
		}
		return l.a, l.b
	}
	for _, l := range links {
		a, b := ends(l)
		if !b.sideOK() || b.labeledBefore || b.labeledAfter || b.node.IsTable() {
			continue
		}

		// Count inversions with the original port and with one to the
		// left of the row. Sweeping past a node flips the contribution
		// of precisely the edges incident to that node.
		clear(delta)
		original, cost := 0, 0
		for _, other := range links {
			u, v := ends(other)
			if (a.order-u.order)*(b.order-v.order) < 0 {
				original++
			}
			if b.order > v.order {
				cost++
				delta[u.order]--
			} else if b.order < v.order {
				delta[u.order]++
			}
		}
		if original < 3 {
			continue
		}
		for i, u := range r.cells[1:] {
			cost += delta[i]
			gain := original - cost
			// Require at least three saved crossings for two extra
			// bends. Penalize each arc to favor fewer outer tracks.
			if gain < 3 || u.group != a.group || r.cells[i].group != a.group {
				continue
			}
			left := r.cells[i].x + r.cells[i].w/2
			right := u.x - u.w/2
			if right-left < layoutgraph.MinPortClearance {
				continue
			}
			lo, hi := 2*i+1, 2*a.order
			if lo > hi {
				lo, hi = hi, lo
			}
			choices = append(choices, outerArc{link: l, x: (left + right) / 2, gain: gain - 1, lo: lo, next: heads[hi]})
			heads[hi] = len(choices) - 1
		}
	}
	if len(choices) == 1 {
		return nil
	}
	if err := p.guard.Add(int64(n) * int64(n+len(choices))); err != nil {
		return err
	}
	r.perimeter = selectOuterArcs(heads, choices, incoming)
	return nil
}

// Select disjoint or nested arcs. In [i,j), either leave j-1 alone
// or use it as the end of an arc. The portions before and inside that
// arc are then independent. Excluding both ends from the subproblems
// gives each node and each gap at most one outer connection.
func selectOuterArcs(heads []int, choices []outerArc, incoming bool) bool {
	n := len(heads)
	type result struct{ score, choice int16 }
	tab := make([]result, n*n)
	for j := 1; j < n; j++ {
		for i := 0; i < j; i++ {
			best := result{score: tab[i*n+j-1].score}
			for k := heads[j-1]; k != 0; k = choices[k].next {
				a := choices[k]
				if a.lo < i {
					continue
				}
				gain := tab[i*n+a.lo].score + int16(a.gain) + tab[(a.lo+1)*n+j-1].score
				if gain > best.score {
					best = result{gain, int16(k)}
				}
			}
			tab[i*n+j] = best
		}
	}

	// A containing arc takes one track beyond its innermost drawing.
	// Mark the projected port fixed so matchPorts can order the other
	// end against it before any physical turns are assigned.
	var commit func(i, j int) int8
	commit = func(i, j int) int8 {
		var level int8
		for i < j {
			k := tab[i*n+j].choice
			if k == 0 {
				j--
				continue
			}
			arc := choices[k]
			lane := 1 + commit(arc.lo+1, j-1)
			level = max(level, lane)
			j = arc.lo
			l := arc.link
			if incoming {
				l.outerTrack = lane
				l.ex = arc.x - l.b.x
				l.slotB = -1
			} else {
				l.outerTrack = -lane
				l.dx = arc.x - l.a.x
				l.slotA = -1
			}
		}
		return level
	}
	return commit(0, n-1) > 0
}
