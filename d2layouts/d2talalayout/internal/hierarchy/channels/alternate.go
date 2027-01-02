package channels

// A long branch may be trapped between two shorter ones despite
// having no dependencies in common. Walk the exposed frontier of
// the graph, always taking the rightmost available vertex. Group
// consecutive vertices until a dependency needs a new row.
func (p *plan) sweepRanks(search *fanSearch) error {
	if p.crossings == 0 || p.rowPorts || len(p.wires) > 64 || len(p.cells) > 64 || p.slots == 0 || p.slots > 192 {
		return nil
	}
	f := p.wires[0].from.parent
	frames := !p.singleScope()
	if frames {
		f = p.root
		if p.regularRanks() || len(f.edges) == 0 || len(f.children)+1 == len(p.cells) {
			return nil
		}
	}
	for i := range p.cells {
		p.cells[i].seen = i
	}
	winner := p
	var spare *plan
	reverse := false
	var last [64]int
	for _, forward := range []bool{true, false} {
		// Keep the new order after a substantial gain.
		if winner.crossings*5 <= p.crossings*4 {
			break
		}
		var topo [64]*cell
		var degree, ranks [64]int
		for _, v := range f.children {
			degree[v.seen] = len(v.before)
			if !forward {
				degree[v.seen] = len(v.after)
			}
		}
		for k := range f.children {
			var pick *cell
			for _, v := range f.children {
				if degree[v.seen] == 0 && (pick == nil || v.key > pick.key) {
					pick = v
				}
			}
			if pick == nil {
				return nil
			}
			degree[pick.seen] = -1
			if forward {
				topo[k] = pick
				for _, l := range pick.after {
					degree[l.wire.to.seen]--
				}
			} else {
				topo[len(f.children)-k-1] = pick
				for _, l := range pick.before {
					degree[l.wire.from.seen]--
				}
			}
		}
		level := 0
		changed := false
		for _, v := range topo[:len(f.children)] {
			for _, l := range v.before {
				level = max(level, ranks[l.wire.from.seen]+1)
			}
			ranks[v.seen] = level
			changed = changed || v.rank != level
		}
		// Long chains can exchange a branch for one or two extra
		// ranks. Avoid stretching a wide stage into a long serial
		// pipeline unless only a couple of crossings stand in the
		// way of a planar order.
		extra := level + 1 - len(f.rows)
		if !changed || last == ranks || p.crossings > 2 && extra > 3 {
			continue
		}
		last = ranks
		q := p.stagger(spare, f, level+1, ranks[:])
		if p.crossings > 3 {
			q.threshold = p.crossings
		}
		ok, err := q.arrange(frames)
		if !ok || err != nil {
			return err
		}
		// A sweep that triples the crossing count and lengthens
		// already long paths is a poor starting point for a refit.
		longer := p.crossings > 8 && q.slots > p.slots
		if !frames && p.slots >= len(p.wires) && 2*q.slots > 3*p.slots {
			longer = true
		}
		if longer && q.crossings > 3*p.crossings {
			spare = q
			continue
		}
		// When long edges dominate the drawing, start with the
		// free end of the sweep. Otherwise keep the ordinary fan
		// order. Refit the winner from the opposite end.
		fromEnd := forward && p.slots > len(p.cells)+len(p.wires)
		if err := q.refitFans(search, fromEnd); err != nil {
			return err
		}
		if frames {
			if err := q.refitFrames(search, fromEnd); err != nil {
				return err
			}
		}
		if q.crossings < winner.crossings {
			if winner != p {
				spare = winner
			} else {
				spare = nil
			}
			winner = q
			reverse = !fromEnd
		} else {
			spare = q
		}
	}
	if winner != p {
		*p = *winner
		if frames {
			return p.refitFrames(search, reverse)
		}
		return p.refitFans(search, reverse)
	}
	return nil
}
