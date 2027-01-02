package channels

import (
	"slices"

	"github.com/d2lang/d2/lib/geo"
)

// Give one-way arrows priority. A written line that closes a cycle
// yields to the arrows and the lines preceding it. No traversal is
// necessary for the common case with only directed edges.
func (p *plan) orient(c *cell) error {
	connect := func(w *wire) {
		w.from.out = append(w.from.out, w)
		w.to.in = append(w.to.in, w)
	}
	// In a single layer of peers, a return leg shares ranks with its
	// request. A frame bundles distinct flows, so leave the direction
	// of those to the general cycle breaker.
	flat := c == p.root && c.node == nil && len(c.children)+1 == len(p.cells) && !p.dock
	if flat {
		for _, v := range c.children {
			if v.node.IsContainer() {
				flat = false
				break
			}
		}
	}
	for _, w := range c.edges {
		if w.edge.IsDirected() {
			if flat && !w.edge.HasTableColumn() {
				if err := p.guard.Add(int64(len(w.from.in))); err != nil {
					return err
				}
				for _, other := range w.from.in {
					if other.from == w.to && !other.edge.HasTableColumn() {
						w.start, w.end = w.end, w.start
						w.from, w.to = w.to, w.from
						break
					}
				}
			}
			connect(w)
		}
	}
	pending := c.edges
	if p.weak == balanceArrows {
		pending = make([]*wire, 0, len(c.edges))
		for _, w := range c.edges {
			if !w.edge.IsDirected() && !w.edge.HasSourceArrow() {
				pending = append(pending, w)
			}
		}
		for _, w := range c.edges {
			if w.edge.HasSourceArrow() && w.edge.HasTargetArrow() {
				pending = append(pending, w)
			}
		}
	}
	var stack []*cell
	for i, w := range pending {
		if w.edge.IsDirected() {
			continue
		}
		if p.weak == reverseLinks || p.weak == byDeclaration && w.from.first > w.to.first || p.weak == balanceArrows && w.edge.HasSourceArrow() && len(w.from.out)-len(w.from.in) < len(w.to.out)-len(w.to.in) {
			w.start, w.end = w.end, w.start
			w.from, w.to = w.to, w.from
		}
		stack = append(stack[:0], w.to)
		w.to.seen = i + 1
		for len(stack) > 0 {
			v := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if v == w.from {
				w.from, w.to = w.to, w.from
				w.start, w.end = w.end, w.start
				break
			}
			if err := p.guard.Add(int64(len(v.out) + 1)); err != nil {
				return err
			}
			for _, e := range v.out {
				if e.to.seen != i+1 {
					e.to.seen = i + 1
					stack = append(stack, e.to)
				}
			}
		}
		connect(w)
	}
	return nil
}

// cycleStart is reached only when peeling sources stalls. Use seen
// for the remaining exit counts. Pruning sinks also prunes the
// chains leading to them, so no downstream branch is reversed to
// break a cycle. Every edge is visited once across all such calls.
func (c *cell) cycleStart(sinks []*cell) (*cell, []*cell) {
	first := sinks == nil
	if first {
		sinks = make([]*cell, 0, len(c.children))
		for _, v := range c.children {
			// Repeated arrows between the same two terminals count
			// once when deciding which frame to put first in a
			// cycle. Keep every copy for fitting ports and paths.
			if len(v.children) > 0 && v.order > 1 {
				pairs := make(map[[2]*cell]bool)
				for _, w := range v.in {
					if w.from.order <= 0 {
						continue
					}
					key := [2]*cell{w.start, w.end}
					if pairs[key] {
						w.duplicate = true
						v.order--
					}
					pairs[key] = true
				}
			}
			v.seen = len(v.out)
			if v.seen == 0 {
				sinks = append(sinks, v)
			}
		}
	}
	for j := 0; j < len(sinks); j++ {
		for _, e := range sinks[j].in {
			if u := e.from; u.seen > 0 {
				u.seen--
				if u.seen == 0 {
					sinks = append(sinks, u)
				}
			}
		}
	}
	var pick *cell
	best := 0
	for _, v := range c.children {
		if v.order <= 0 || v.seen == 0 {
			continue
		}
		cost := v.order
		// A hub can dispatch to many frames and receive a reply
		// from each. One wire in every such pair must run back.
		// Discount these unavoidable reversals when choosing the
		// initial source, before its peers are spread over many
		// ranks. Scan the incident edges only on this first pass.
		if first && len(v.children) > 0 && v.order >= 4 && len(v.out) >= v.order {
			peers := make(map[*cell]int)
			for _, e := range v.out {
				if !e.duplicate && e.to.order > 0 {
					peers[e.to]++
				}
			}
			for _, e := range v.in {
				if !e.duplicate && peers[e.from] > 0 {
					peers[e.from]--
					cost--
				}
			}
		}
		if pick == nil || cost < best ||
			cost == best && (v.rank > pick.rank || v.rank == pick.rank && len(v.out) > len(pick.out)) {
			pick = v
			best = cost
		}
	}
	return pick, sinks[:0]
}

// Peel sources in declaration order. At a cycle, prefer a vertex with
// few incoming edges and a large number of outgoing branches.
// A reverse sweep then shortens branches with slack on the incoming side.
func (p *plan) rank(c *cell, alternate bool) error {
	n := len(c.children)
	if err := p.guard.Add(2*int64(n) + 5*int64(len(c.edges))); err != nil {
		return err
	}
	if err := p.orient(c); err != nil {
		return err
	}
	var sinks []*cell
	order := make([]*cell, 0, n)
	for _, v := range c.children {
		v.order = len(v.in)
		if v.order == 0 {
			order = append(order, v)
		}
	}
	for i := 0; i < n; i++ {
		if i == len(order) {
			if err := p.guard.Add(int64(n)); err != nil {
				return err
			}
			var pick *cell
			pick, sinks = c.cycleStart(sinks)
			// A feedback edge can sit across the entire drawing.
			// On a second pass, start the cycle at its predecessor.
			if alternate {
				for _, w := range pick.in {
					if u := w.from; u != pick && u.order > 0 && u.order <= pick.order+1 {
						pick = u
						break
					}
				}
				alternate = false
			}
			pick.seen = 0
			sinks = append(sinks, pick)
			order = append(order, pick)
		}
		v := order[i]
		v.order = -1
		for _, w := range v.out {
			u := w.to
			if u.order > 0 && !w.duplicate {
				u.rank = max(u.rank, v.rank+1)
				u.order--
				if u.order == 0 {
					order = append(order, u)
				}
			}
		}
		for _, w := range v.in {
			u := w.from
			if u.order >= 0 {
				u.rank = max(u.rank, v.rank+1)
			}
		}
	}
	levels := 1
	for _, v := range order {
		levels = max(levels, v.rank+1)
	}
	var delayed *cell
	if p.weak == balanceArrows && !p.hasBidirectionalEdges() && levels > 3 {
		for _, v := range order {
			if len(v.out) == 0 && len(v.in) > 1 && v.exits == 0 && v.rank < levels-2 && (delayed == nil || v.rank < delayed.rank) {
				delayed = v
			}
		}
		if delayed != nil {
			delayed.rank = levels
			levels++
		}
	}
	for _, v := range slices.Backward(order) {
		earliest := levels
		balance := v.exits
		for _, ww := range [][]*wire{v.in, v.out} {
			for _, w := range ww {
				u := w.to
				if u == v {
					u = w.from
				}
				if u.rank > v.rank {
					earliest = min(earliest, u.rank)
					balance++
				} else {
					balance--
				}
			}
		}
		// A leaf with one incoming wire can follow its parent
		// anywhere. Leave it loose until the forward pass, so it
		// does not pin a fork far from the rest of its successors.
		freeLeaf := false
		if sinks == nil && len(c.children)+1 == len(p.cells) && len(v.in) == 1 && len(v.out) == 0 {
			src := v.in[0].from
			freeLeaf = len(src.in) == 0 && len(src.out) > 1
		}
		if balance >= 0 || freeLeaf {
			v.rank = earliest - 1
		}
	}
	// Pull balanced chains back as a unit. A single backwards
	// sweep cannot move a chain held in place by its own next link.
	for _, v := range order {
		low, balance := 0, v.exits
		for _, ws := range [][]*wire{v.in, v.out} {
			for _, w := range ws {
				u := w.to
				if u == v {
					u = w.from
				}
				if u.rank > v.rank {
					balance++
				} else {
					low = max(low, u.rank+1)
					balance--
				}
			}
		}
		if balance <= 0 && v != delayed {
			v.rank = low
		}
	}
	if levels == 2 && c.parent != nil {
		c.faceSharedLeaves()
	}
	c.rows = make([]row, levels)
	for _, v := range c.children {
		c.rows[v.rank].add(v)
	}
	// Incoming and outgoing links exert the same pull on the contents
	// of a frame as on the frame itself. Propagate their direction before
	// ranking the children, so an unconstrained exit can use the last row.
	for _, w := range c.edges {
		delta := 1
		if w.from.rank > w.to.rank {
			delta = -1
		}
		for v := w.start; v != w.from; v = v.parent {
			v.exits += delta
		}
		for v := w.end; v != w.to; v = v.parent {
			v.exits -= delta
		}
	}
	for _, v := range c.children {
		if len(v.children) > 0 {
			if err := p.rank(v, alternate); err != nil {
				return err
			}
		}
	}
	return nil
}

// When all the leaves of a local fan also take input from outside
// the frame, put the local hub on the far side of the leaves. The two
// sets of arrows can then meet without interleaving. Mirror the rule
// for an output fan. A direction on the frame itself takes precedence.
func (c *cell) faceSharedLeaves() {
	n := len(c.edges)
	if n < 3 || c.node.Graph.Direction(c.node) != geo.NONE {
		return
	}
	first := c.edges[0]
	hub := first.from
	sink := len(first.to.in) == n
	if sink {
		hub = first.to
	} else if len(hub.out) != n {
		return
	}
	if len(hub.children) != 0 || len(hub.node.Edges) != n {
		return
	}
	for _, w := range c.edges {
		if sink {
			if w.to != hub || len(w.from.out) != 1 || w.from.exits <= 0 {
				return
			}
		} else if w.from != hub || len(w.to.in) != 1 || w.to.exits >= 0 {
			return
		}
	}
	for _, v := range c.children {
		if len(v.in)+len(v.out) != 0 {
			v.rank = 1 - v.rank
		}
	}
}
