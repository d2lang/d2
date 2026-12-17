package d2grid

import (
	"math"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/lib/geo"
)

// Two parallel lines can leave too little space to slide either one
// by itself. Move them together and keep each caption on its own call.
func (p *loopPlan) spreadCalls(half float64) bool {
	for _, m := range p.labels() {
		e := m.edge
		if e == nil || !m.movable() || e.Src == e.Dst {
			continue
		}
		crowded := p.crowdedTip(e, half) != nil
		if !crowded && !m.coversWire(m.original, p.edges) {
			continue
		}
		pair := cellPair{e.Src, e.Dst}
		for i, o := range p.edges {
			if p.portsTested >= maxPortTrials || p.searches >= maxCaptionSearches {
				return false
			}
			if o == e || !pair.connects(o) || !crowded && !m.coversWire(m.original, p.edges[i:i+1]) {
				continue
			}
			// When two wires cut through the same caption, try moving
			// those wires first. Its owner may already occupy the best lane.
			for _, other := range p.edges {
				if other != e && other != o && pair.connects(other) && p.spreadPair(other, o, half) {
					return true
				}
			}
			if p.spreadPair(e, o, half) || crowded && p.openSide(e, o, half) {
				return true
			}
		}
	}
	return false
}

// Trace each end perpendicular to its own face. With a wider
// destination, the two lines can fan out to make room for text.
// Check the final angle against both outlines before using it.
func parallelPath(e *d2graph.Edge, horizontal bool, lo, hi, slot, spread, half float64) geo.Route {
	a, b := loopSpan(e.Src.Box, !horizontal)
	c, d := loopSpan(e.Dst.Box, !horizontal)
	if b <= c {
		a, d = b, c
	} else if d > a {
		return nil
	}
	port := func(n *d2graph.Object, at, far float64) (*geo.Point, float64) {
		start, end := loopSpan(n.Box, horizontal)
		pos := slot
		if spread < 0 && start+half < lo {
			pos = max(start+half, slot+spread)
		}
		if spread > 0 && end-half > hi {
			pos = min(end-half, slot+spread)
		}
		return slideHit(n, lanePoint(at, pos, horizontal), lanePoint(far, pos, horizontal), horizontal), pos
	}
	x, u := port(e.Src, a, d)
	y, v := port(e.Dst, d, a)
	if x == nil || y == nil {
		return nil
	}
	if u != v && (!leavesFace(e.Src, x, y) || !leavesFace(e.Dst, y, x)) {
		return nil
	}
	return geo.Route{x, y}
}

func (p *loopPlan) spreadPair(e, o *d2graph.Edge, half float64) bool {
	if p.portsTested >= maxPortTrials || p.searches+3 > maxCaptionSearches || !p.canSlide(e.Src) || !p.canSlide(e.Dst) {
		return false
	}
	horizontal := e.Src.TopLeft.X >= e.Dst.TopLeft.X+e.Dst.Width || e.Dst.TopLeft.X >= e.Src.TopLeft.X+e.Src.Width
	a, b := loopSpan(e.Src.Box, horizontal)
	c, d := loopSpan(e.Dst.Box, horizontal)
	// Let the wings extend two pixels past a corner. Their actual
	// footprints are checked against other arrows and cells below.
	lo, hi := max(a, c)+half-2, min(b, d)-half+2
	step := 2*half + 4
	if hi-lo < step {
		return false
	}
	mid := (lo + hi) / 2

	// The same lane can have several partners and can carry either
	// call. Trace each pair of endpoints once, including failed tries.
	type lane struct {
		slot, spread float64
		path         geo.Route
	}
	lanes := make([]lane, 0, 24)
	pathFor := func(slot, spread, minimum float64, reverse bool) geo.Route {
		i := 0
		for i < len(lanes) && (lanes[i].slot != slot || lanes[i].spread != spread) {
			i++
		}
		if i == len(lanes) {
			path := parallelPath(e, horizontal, lo, hi, slot, spread, half)
			lanes = append(lanes, lane{slot, spread, path})
		}
		path := lanes[i].path
		if path == nil || math.Hypot(path[0].X-path[1].X, path[0].Y-path[1].Y) < minimum {
			return nil
		}
		if !reverse {
			return path
		}
		return geo.Route{path[1], path[0]}
	}

	trial := *p
	trial.captions = make([]captionMove, 0, len(p.labels())+3)
	pair := cellPair{e.Src, e.Dst}
	var third *d2graph.Edge
	var caption geo.Box
	for _, m := range p.labels() {
		if m.edge == e || m.edge == o {
			continue
		}
		if third == nil && m.edge != nil && m.movable() && pair.connects(m.edge) {
			third = m.edge
			caption = m.original
			continue
		}
		trial.captions = append(trial.captions, m)
	}
	fixed := len(trial.captions)
	var left, right float64
	if third != nil {
		// When the third call has a wide label, leave room on both sides.
		left, right = loopSpan(&caption, horizontal)
		left -= half + 2
		right += half + 2
	}

	// A return call can use the same ports in reverse. Check its
	// own arrow sizes even when it reuses an existing lane.
	gap, otherGap := minimumLinkGap(e, 0, false), minimumLinkGap(o, 0, false)

	// Keep both lines straight if possible. Start with the center
	// and the two outside slots, then leave room for another arrival.
	for _, extra := range [...][2]float64{{0, 0}, {0, step}, {-step, 0}, {-step, step}} {
		for _, slots := range [...][2]float64{
			{mid - step/2, mid + step/2}, {lo, hi}, {hi - step, hi}, {lo, lo + step},
			{lo + half + 3, hi}, {lo, hi - half - 3}, {hi - 2*step, hi}, {lo, lo + 2*step},
			{lo + half + 6, hi}, {lo, hi - half - 6}, {mid, hi}, {lo, mid}, {left, right},
		} {
			if slots[0] < lo || slots[1] > hi || slots[1]-slots[0] < step {
				continue
			}
			for i := range 2 {
				if p.portsTested >= maxPortTrials || p.searches+3 > maxCaptionSearches {
					return false
				}
				p.portsTested++
				x := pathFor(slots[i], extra[i], gap, false)
				if x == nil {
					continue
				}
				y := pathFor(slots[1-i], extra[1-i], otherGap, e.Src != o.Src)
				if y == nil {
					continue
				}
				// Test both replacements against one another and the fixed
				// obstacles. The two original paths are restored on failure.
				trial.captions = trial.captions[:fixed]
				old, other := e.Route, o.Route
				e.Route, o.Route = x, y
				if trial.fitsLine(e, half) && trial.fitsLine(o, half) && p.placeParallelLabels(&trial, e, o, third, nil) {
					p.captions = nil
					return true
				}
				e.Route, o.Route = old, other
			}
		}
	}
	return false
}

func (p *loopPlan) fitsLine(e *d2graph.Edge, half float64) bool {
	a, b := e.Route[0], e.Route[1]
	strip := loopStrip(a, b, 3)
	for _, n := range p.objects {
		if n != e.Src && n != e.Dst && strip.Overlaps(*n.Box) {
			return false
		}
	}
	return !p.occupied(e, e.Src, a, half) && !p.occupied(e, e.Dst, b, half) && p.clearLine(e, e.Route, nil, nil)
}

// Keep the new positions provisional until every caption fits.
func (p *loopPlan) placeParallelLabels(trial *loopPlan, e, o, third *d2graph.Edge, occupied []geo.Box) bool {
	exchange := occupied != nil
	if !exchange {
		occupied = captionObstacles(p.objects, p.edges, p.frame, 0)
	}
	base := len(trial.captions)
	for _, edge := range [...]*d2graph.Edge{e, o, third} {
		if edge == nil || edge.Label.Value == "" {
			continue
		}
		m := captionMove{edge: edge}
		if edge.LabelPosition == nil || !m.movable() {
			return false
		}
		// Keep each turn visible when placing the text.
		for _, turn := range edge.Route[1 : len(edge.Route)-1] {
			occupied = append(occupied, loopStrip(turn, turn, 3))
		}
		p.searches++
		var box geo.Box
		if exchange {
			box = m.findSpot(p.inner, occupied, trial.captions, p.edges, p.objects, trial)
		} else {
			box = m.place(p.inner, occupied, trial.captions, p.edges)
			if box.TopLeft == nil {
				box = m.placeBeside(p.inner, occupied, trial.captions, p.edges, p.objects)
			}
		}
		if box.TopLeft == nil || m.coversWire(box, p.edges) {
			return false
		}
		m.original = box
		trial.captions = append(trial.captions, m)
	}
	for i := base; i < len(trial.captions); i++ {
		m := &trial.captions[i]
		m.apply(m.original)
	}
	return true
}

// A third call can block one of two usable slots on a narrow face.
// Try taking it around the side with one bend. Keep the turn
// only if both remaining calls fit through the opening.
func (p *loopPlan) openSide(e, o *d2graph.Edge, half float64) bool {
	if !p.canSlide(e.Src) || !p.canSlide(e.Dst) {
		return false
	}
	pair := cellPair{e.Src, e.Dst}
	for _, m := range p.edges {
		if m == e || m == o || !pair.connects(m) {
			continue
		}
		path, side, at := m.Route, m.LabelPosition, m.LabelPercentage
		for _, horizontal := range [...]bool{true, false} {
			a, b := loopSpan(m.Src.Box, horizontal)
			u, v := loopSpan(m.Dst.Box, !horizontal)
			for _, offset := range [...][2]float64{{.5, .1}, {.5, .9}, {.1, .5}, {.9, .5}} {
				if p.portsTested >= maxPortTrials || p.searches >= maxCaptionSearches {
					return false
				}
				bend := lanePoint(u+float64(offset[1]*(v-u)), a+float64(offset[0]*(b-a)), horizontal)
				if !p.tryBend(m, bend, horizontal, half) {
					continue
				}
				p.captions = nil
				if geo.Route(m.Route).Length() <= 2*geo.Route(path).Length() && p.spreadPair(e, o, half) {
					return true
				}
				m.Route, m.LabelPosition, m.LabelPercentage = path, side, at
				p.captions = nil
			}
		}
	}
	return false
}
