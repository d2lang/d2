package channels

// Each wire has a central section between the nearest siblings. Prefixes
// and suffixes are lanes inside these siblings and stay in their frames.
func (w *wire) channelPath() []*link {
	i := 0
	for w.path[i].from != w.from {
		i++
	}
	return w.path[i : i+w.to.rank-w.from.rank]
}

// Only the outside ranks changed. Copy each child order into the
// corresponding row, including every lane on the way out and back.
func (q *plan) keepChildOrder(p *plan) {
	keep := func(v, old *cell) { v.parent.rows[v.rank].cells[old.order] = v }
	for i := 1; i < len(p.cells); i++ {
		v := &p.cells[i]
		if v.parent != p.root && v.group > 0 {
			keep(&q.cells[i], v)
		}
	}
	for i, w := range p.wires {
		path := q.wires[i].path
		for j := 1; j < len(w.path); j++ {
			u := w.path[j].a
			if u.parent == p.root {
				continue
			}
			k := j
			if w.to.encloses(u.parent) {
				k += len(path) - len(w.path)
			}
			keep(path[k].a, u)
		}
	}
}
