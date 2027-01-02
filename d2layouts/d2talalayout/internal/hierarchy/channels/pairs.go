package channels

// An adjacent swap can be blocked by the next rank, even when changing
// both ranks at once removes crossings. Encode each pair of wires as an
// equality between the order of its sources and the order of its targets.
type pairOrder struct{ a, b uint8 }
type preference struct {
	src, dst pairOrder
	cost     uint16
}

// Each comparison refers to one row. Use consecutive IDs modulo 64
// for its bits, even when multiple short rows share the same word range.
type precedes [128]uint64

func (p *plan) refine(rows []*row, shared int) error {
	count := 0
	var bounds [128]pairOrder
	for _, r := range rows {
		if len(r.cells) > 64 || count+len(r.cells) > len(bounds) {
			return nil
		}
		span := pairOrder{uint8(count), uint8(count + len(r.cells))}
		for _, c := range r.cells {
			bounds[count] = span
			c.seen = count
			count++
		}
	}
	// Two fixed positions let a comparison refer to the immutable
	// order of fields within a table as well as the order of cells.
	var initial precedes
	if p.rowPorts && count <= len(initial)-2 {
		initial[count] = 1 << ((count + 1) & 63)
		count += 2
	} else if p.rowPorts {
		return nil
	}
	var buf [257]preference
	rules := buf[:0]
	// A row port can force two references from the same table to
	// cross. On a tie, prefer that over a crossing between unrelated
	// tables. One fewer crossing always outweighs the secondary cost.
	unit, independent := 1, 0
	if p.rowPorts {
		unit = len(buf)
		independent = p.crossings - shared
	}
	fixed := 0
	pair := func(a, b *cell, offset float64) pairOrder {
		if p.rowPorts && a == b && offset != 0 {
			if offset < 0 {
				return pairOrder{uint8(count - 2), uint8(count - 1)}
			}
			return pairOrder{uint8(count - 1), uint8(count - 2)}
		}
		for a.depth > b.depth {
			a = a.parent
		}
		for b.depth > a.depth {
			b = b.parent
		}
		for a.parent != b.parent {
			a, b = a.parent, b.parent
		}
		if a == b || a.parent == nil || a.rank != b.rank || a.group != b.group {
			return pairOrder{}
		}
		return pairOrder{uint8(a.seen), uint8(b.seen)}
	}
	for i := range p.cells {
		for _, r := range p.cells[i].rows {
			for j, x := range r.links {
				for _, y := range r.links[:j] {
					if x.a == y.a && (!p.rowPorts || x.insetA == y.insetA) || x.b == y.b && (!p.rowPorts || x.insetB == y.insetB) {
						continue
					}
					src, dst := pair(x.a, y.a, x.insetA-y.insetA), pair(x.b, y.b, x.insetB-y.insetB)
					if src.a == src.b || dst.a == dst.b {
						return nil
					}
					if src.a > src.b {
						src.a, src.b = src.b, src.a
						dst.a, dst.b = dst.b, dst.a
					}
					// In a complete bipartite subgraph, one of the two
					// diagonals must cross whatever the order at each end.
					cost := unit
					if p.rowPorts && x.wire.start != y.wire.start && x.wire.end != y.wire.end {
						cost++
					}
					opposite := preference{src, pairOrder{dst.b, dst.a}, uint16(cost)}
					cancelled := false
					// A through lane on this rank belongs to a single
					// wire. There cannot be a matching pair with the
					// same sources and the destinations exchanged.
					peers := rules
					if !p.rowPorts && (x.from.node == nil || y.from.node == nil || x.to.node == nil || y.to.node == nil) {
						peers = nil
					}
					for i, r := range peers {
						if r == opposite {
							fixed++
							independent -= cost - unit
							if fixed >= p.crossings {
								return nil
							}
							rules[i] = rules[len(rules)-1]
							rules = rules[:len(rules)-1]
							cancelled = true
							break
						}
					}
					if !cancelled {
						rules = append(rules, preference{src, dst, uint16(cost)})
					}
					if len(rules) >= len(buf) {
						return nil
					}
				}
			}
		}
	}
	if len(rules) == 0 {
		return nil
	}
	work := 16000
	threshold := p.crossings
	if p.threshold > 0 {
		work = 8000
		threshold = min(p.threshold, p.crossings)
		if fixed >= threshold {
			return nil
		}
	}
	if threshold-fixed <= 2 && !p.rowPorts && len(p.cells) > len(p.root.children)+1 {
		work = 42000
	}
	limit := (threshold - fixed) * unit
	if threshold == p.crossings {
		limit += independent
	}
	s := pairSearch{budget: work / (count + len(rules)), bounds: &bounds, best: limit, rules: rules}
	// Reversing every row preserves every crossing unless a
	// table port has a fixed order. Break that symmetry at the
	// first comparison, keeping the incumbent's orientation.
	if !p.rowPorts {
		first := rules[0].src
		initial.add(first.a, first.b, bounds[first.a])
	}
	s.visit(&initial)
	if err := p.guard.Add(int64(work - s.budget*(count+len(rules)))); err != nil {
		return err
	}
	if s.best >= limit {
		return nil
	}
	for _, r := range rows {
		for i := 0; i < len(r.cells); i++ {
			j := i
			for k := i + 1; k < len(r.cells); k++ {
				if s.answer[r.cells[k].seen]&(1<<(r.cells[j].seen&63)) != 0 {
					j = k
				}
			}
			v := r.cells[j]
			copy(r.cells[i+1:j+1], r.cells[i:j])
			r.cells[i] = v
		}
	}
	p.root.index(0, 1)
	p.crossings = s.best/unit + fixed
	return nil
}

type pairSearch struct {
	budget, best int
	bounds       *[128]pairOrder
	rules        []preference
	answer       precedes
}

// Branch on one undecided pair at a time, first choosing one whose
// partner already has an order. Adding a comparison propagates its
// transitive consequences to every earlier sibling. A failed branch
// discards just its local copy of the partial order.
func (s *pairSearch) visit(ord *precedes) {
	if s.budget <= 0 || s.best == 0 {
		return
	}
	s.budget--
	cost := 0
	var pick pairOrder
	priority := -1
	propagated := false
	for _, r := range s.rules {
		u, v := ord.get(r.src), ord.get(r.dst)
		if u != 0 && v != 0 {
			if u != v {
				cost += int(r.cost)
				if cost >= s.best {
					return
				}
			}
			continue
		}
		a := r.src
		if u != 0 {
			a = r.dst
		}
		if u != 0 || v != 0 {
			if u+v < 0 {
				a.a, a.b = a.b, a.a
			}
			// If disagreeing would already lose, resolve this
			// comparison now. Later rules see its consequences
			// without requiring another full scan for each one.
			if s.best <= cost+int(r.cost) {
				if propagated {
					if s.budget <= 0 {
						return
					}
					s.budget--
				}
				ord.add(a.a, a.b, s.bounds[a.a])
				propagated = true
			} else if priority < 1 {
				pick = a
				priority = 1
			}
		} else if priority < 0 {
			pick = a
			priority = 0
		}
	}
	if propagated {
		s.visit(ord)
		return
	}
	if priority < 0 {
		s.best = cost
		s.answer = *ord
		return
	}
	a, b := pick.a, pick.b
	if priority == 0 && a > b {
		a, b = b, a
	}
	// The opposite of a known preference costs at least one
	// crossing. Only copy the order if both choices can still win.
	if priority == 1 && s.best <= cost+1 {
		ord.add(a, b, s.bounds[a])
		s.visit(ord)
		return
	}
	next := *ord
	next.add(a, b, s.bounds[a])
	s.visit(&next)
	if s.best <= cost || priority == 1 && s.best <= cost+1 {
		return
	}
	ord.add(b, a, s.bounds[b])
	s.visit(ord)
}

func (o *precedes) get(p pairOrder) int {
	return int(o[p.a]>>(p.b&63)&1) - int(o[p.b]>>(p.a&63)&1)
}

func (o *precedes) add(a, b uint8, span pairOrder) {
	later := o[b] | 1<<(b&63)
	o[a] |= later
	for i := span.a; i < span.b; i++ {
		if o[i]&(1<<(a&63)) != 0 {
			o[i] |= later
		}
	}
}
