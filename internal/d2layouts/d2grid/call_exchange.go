package d2grid

import (
	"slices"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/lib/geo"
)

// When the outer lane carries the shorter label, exchanging lanes can
// uncover the other call without a detour. Keep the calls' directions
// and test the new arrowheads before committing either label.
func (p *loopPlan) exchangeCalls(half float64) {
	// Only the chosen edge paths and positions outlive this search.
	search := callExchange{loopPlan: *p}
	// First try pairs across the panel. If two labels need the same
	// outside lane, a third call can release a better one for each.
	search.exchangeLanes(half, false, 8)
	search.exchangeLanes(half, true, 30)
}

// Cells and the panel heading stay fixed. Reuse the trial space for
// failed permutations, keeping it local to this one grid.
type callExchange struct {
	loopPlan
	fixed   []geo.Box
	pending []captionMove
}

func (p *callExchange) fixedObstacles() []geo.Box {
	if p.fixed == nil {
		p.fixed = captionObstacles(p.objects, nil, p.frame, 2*len(p.edges))
	}
	return p.fixed
}

// Share the trial limit across the whole grid. In a group of seven
// calls there are already thirty choices for two partners.
func (p *callExchange) exchangeLanes(half float64, three bool, budget int) {
nextCall:
	for _, e := range p.edges {
		if e.Src == e.Dst || len(e.Route) > 8 || e.Label.Value == "" {
			continue
		}
		m := p.callLabel(e)
		if m == nil || !m.movable() {
			continue
		}
		// Stretching can leave the whole line clear but put its label
		// against a cell, the panel heading or a neighboring label.
		if !m.coversWire(captionBody(e, m.original), p.edges) &&
			!captionBlockedBy(e, m.original, p.fixedObstacles(), p.captions, p.objects) {
			continue
		}
		pair := cellPair{e.Src, e.Dst}
		for _, other := range p.edges {
			if other == e || len(other.Route) > 8 || !pair.connects(other) {
				continue
			}
			if !three {
				if budget == 0 {
					return
				}
				budget--
				if p.exchange(e, other, nil, half) {
					continue nextCall
				}
				continue
			}
			for _, third := range p.edges {
				if third == e || third == other || len(third.Route) > 8 || !pair.connects(third) {
					continue
				}
				if budget == 0 {
					return
				}
				budget--
				if p.exchange(e, other, third, half) {
					continue nextCall
				}
			}
		}
	}
}

// Restore every path if any label fails. A return call borrows a
// private copy in reverse order. The router can still hold the original.
func (p *callExchange) exchange(e, other, third *d2graph.Edge, half float64) bool {
	group := [3]*d2graph.Edge{e, other, third}
	n := 2
	if third != nil {
		n++
	}
	if p.pending == nil {
		p.pending = make([]captionMove, 0, len(p.labels()))
	}
	trial := p.loopPlan
	trial.captions = p.pending[:0]
	for _, m := range p.captions {
		if slices.Contains(group[:n], m.edge) {
			continue
		}
		// A fixed label over one of these paths would obscure a different call.
		if m.edge != nil && m.coversWire(m.original, group[:n]) {
			return false
		}
		trial.captions = append(trial.captions, m)
	}
	var saved [3]geo.Route
	for i, edge := range group[:n] {
		saved[i] = edge.Route
	}
	for i, edge := range group[:n] {
		from := (i + 1) % n
		edge.Route = saved[from]
		if edge.Src != group[from].Src {
			edge.Route = slices.Clone(edge.Route)
			slices.Reverse(edge.Route)
		}
	}

	if occupied := trial.exchangeObstacles(group[:n], half, p.fixedObstacles()); occupied != nil {
		// A shorter caption can take the only usable spot for a longer
		// one. Give each label one chance to choose its position first.
		fixed := len(trial.captions)
		for _, order := range [3][3]*d2graph.Edge{group, {other, e, third}, {third, e, other}} {
			if order[0] == nil || order[0].Label.Value == "" {
				continue
			}
			trial.captions = trial.captions[:fixed]
			if p.placeParallelLabels(&trial, order[0], order[1], order[2], occupied) {
				// The accepted edges now point into the pending slice.
				p.pending = nil
				p.captions = nil
				return true
			}
			// If even the first label could not fit, putting another label
			// down first cannot help it.
			if len(trial.captions) == fixed {
				break
			}
		}
	}
	for i, edge := range group[:n] {
		edge.Route = saved[i]
	}
	return false
}

// Arrowheads stay put while we try the labels in different orders.
// Measure each once and keep the original cells at the front so
// caption placement can still recognize free corners.
func (p *loopPlan) exchangeObstacles(group []*d2graph.Edge, half float64, occupied []geo.Box) []geo.Box {
	for _, o := range p.edges {
		if slices.Contains(group, o) {
			continue
		}
		for _, b := range linkMarkers(o) {
			if b.TopLeft != nil {
				occupied = append(occupied, b)
			}
		}
	}
	for _, e := range group {
		marks := linkMarkers(e)
		if !p.exchangedTips(e, marks, half, occupied[len(p.objects):]) {
			return nil
		}
		for _, b := range marks {
			if b.TopLeft != nil {
				occupied = append(occupied, b)
			}
		}
	}
	return occupied
}

// The shafts are unchanged, but a return arrow can now land on a
// shorter segment, on another marker or at the edge of a neighboring cell.
func (p *loopPlan) exchangedTips(e *d2graph.Edge, marks tipBoxes, half float64, others []geo.Box) bool {
	if p.crowdedTip(e, half) != nil {
		return false
	}
	r := geo.Route(e.Route)
	if len(r) == 2 && r.Length() < minimumLinkGap(e, 0, false) {
		return false
	}
	if marks[0].TopLeft != nil && marks[1].TopLeft != nil && marks[0].Overlaps(marks[1]) {
		return false
	}
	for end, b := range marks {
		if b.TopLeft == nil {
			continue
		}
		node, run := e.Src, r[:2]
		if end == 1 {
			node, run = e.Dst, r[len(r)-2:]
		}
		if run.Length() < minimumTurnGap(e)/2 {
			return false
		}
		for _, n := range p.objects {
			if node != n && n.Box.Overlaps(b) {
				return false
			}
		}
		for _, m := range p.captions {
			if m.original.Overlaps(b) {
				return false
			}
		}
		for _, m := range others {
			if m.Overlaps(b) {
				return false
			}
		}
		for _, o := range p.edges {
			for i, t := range o.Route[1:] {
				if e == o && (end == 0 && i == 0 || end == 1 && i == len(r)-2) {
					continue
				}
				if hitsLoopStrip(b, geo.Segment{Start: o.Route[i], End: t}) {
					return false
				}
			}
		}
	}
	return true
}
