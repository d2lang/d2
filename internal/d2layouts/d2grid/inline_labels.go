package d2grid

import (
	"math"

	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

// Text halfway between parallel calls can read as part of either one.
// Try putting it on the wire it describes without growing the grid. Settle
// bends first so a straight call can use the room they free up.
func (p *Placement) alignCalls(plan *loopPlan, half float64) {
	var occupied []geo.Box
	groups := 0
	// A second caption on the same pair would repeat the entire search.
	// Retry only after a move or when another pair gets a turn.
	var failed cellPair
	for _, bent := range [...]bool{true, false} {
		for _, e := range plan.edges {
			if bent != (len(e.Route) > 2) || e.Src == e.Dst || e.Label.Value == "" || e.LabelPosition == nil {
				continue
			}
			if e.Attributes.LabelPosition != nil || e.HasIcon() {
				continue
			}
			side, at := captionFraction(e)
			if side == label.UnlockedMiddle {
				continue
			}
			pair := linkPair(e.Src, e.Dst)
			var m *captionMove
			var j int
			for _, other := range plan.edges {
				if other == e || linkPair(other.Src, other.Dst) != pair {
					continue
				}
				if occupied == nil {
					// The preceding pass may have moved both ends of a call.
					plan.captions = nil
					plan.inner = p.routeBounds(plan.frame)
					occupied = captionObstacles(plan.objects, plan.edges, plan.frame, 0)
				}
				if m == nil {
					m = plan.callLabel(e)
					if m == nil {
						break
					}
					path := geo.Route(e.Route)
					_, j = path.GetPointAtDistance(at * path.Length())
				}
				a, b := e.Route[j], e.Route[j+1]
				horizontal := math.Abs(a.Y-b.Y) <= laneTolerance
				if !horizontal && math.Abs(a.X-b.X) > laneTolerance {
					break
				}
				if !plan.betweenCalls(m, a, other, horizontal, true) {
					continue
				}
				// Limit joint moves separately from the cheap single-label checks.
				if !bent && groups < 8 && pair != failed {
					groups++
					if plan.alignStraight(pair, half, occupied, horizontal) {
						occupied = nil
						failed = cellPair{}
						break
					}
					failed = pair
				}
				if plan.centerOnSegment(m, j, at, occupied) {
					failed = cellPair{}
				}
				break
			}
		}
	}
}

func (p *loopPlan) callLabel(e *d2graph.Edge) *captionMove {
	for i := range p.labels() {
		if p.captions[i].edge == e {
			return &p.captions[i]
		}
	}
	return nil
}

// Tracing and rounding the two tips can leave them slightly out of line.
const laneTolerance = 1.5

func laneCoords(p *geo.Point, horizontal bool) (along, across float64) {
	if horizontal {
		return p.X, p.Y
	}
	return p.Y, p.X
}

func (p *loopPlan) betweenCalls(m *captionMove, a *geo.Point, other *d2graph.Edge, horizontal, checkNeighbor bool) bool {
	x, y := laneCoords(m.original.Center(), horizontal)
	_, own := laneCoords(a, horizontal)
	for i, b := range other.Route[1:] {
		u, peer := laneCoords(other.Route[i], horizontal)
		v, end := laneCoords(b, horizontal)
		if math.Abs(end-peer) > laneTolerance || x < min(u, v) || x > max(u, v) {
			continue
		}
		// Distances within a few pixels of one another are hard to tell apart.
		if math.Abs(peer-y) <= math.Abs(own-y)+4 {
			return true
		}
		// Two captions can share the gap. Free the bent call's side first
		// when its neighbor would otherwise have nowhere to go.
		if checkNeighbor && len(m.edge.Route) > 2 && (y-own)*(y-peer) < 0 {
			if n := p.callLabel(other); n != nil {
				_, z := laneCoords(n.original.Center(), horizontal)
				if (z-own)*(z-peer) < 0 && math.Abs(own-z) <= math.Abs(peer-z)+4 {
					return true
				}
			}
		}
	}
	return false
}

func (p *loopPlan) centerOnSegment(m *captionMove, j int, at float64, occupied []geo.Box) bool {
	path := geo.Route(m.edge.Route)
	total := path.Length()
	if total <= 0 {
		return false
	}
	base, length := path[:j+1].Length(), path[j:j+2].Length()
	position := func(v float64) float64 { return (base + float64(v*length)) / total }
	if p.inlineAt(m, j, occupied, position(.5), at, position(.35), position(.65), position(.25), position(.75)) {
		m.apply(m.original)
		return true
	}
	return false
}

func (p *loopPlan) inlineAt(m *captionMove, j int, occupied []geo.Box, positions ...float64) bool {
	e := m.edge
	var c d2target.Connection
	adj := exportRoute(&c, e)
	c.LabelPosition = label.UnlockedMiddle.String()
	// Test the projected position, including any rounding of
	// the endpoints. Never jump a turn or displace a moving icon's label.
	if c.SequenceRole != "" || c.SequenceLabelOffsetY != 0 || c.MotionLabel != nil || c.IconAnimation != nil {
		return false
	}
	for _, at := range positions {
		at = float64(float32(at))
		c.LabelPercentage = adj.Project(at)
		pos, seg := label.UnlockedMiddle.GetPointOnRoute(c.Route, c.StrokeWidth, c.LabelPercentage, float64(c.LabelWidth), float64(c.LabelHeight))
		if pos == nil || seg != j {
			continue
		}
		b := captionAt(&c, pos)
		if !p.inner.Contains(b.TopLeft) || !p.inner.Contains(&geo.Point{X: b.TopLeft.X + b.Width, Y: b.TopLeft.Y + b.Height}) {
			continue
		}
		if p.inlineFits(m, j, b, occupied) {
			m.side, m.at, m.original = c.LabelPosition, at, b
			return true
		}
	}
	return false
}

func (p *loopPlan) inlineFits(m *captionMove, j int, b geo.Box, occupied []geo.Box) bool {
	e := m.edge
	// Leave a little visible line at each end of the text.
	r := b
	pt := *b.TopLeft
	r.TopLeft = &pt
	if math.Abs(e.Route[j].Y-e.Route[j+1].Y) <= laneTolerance {
		pt.X -= 3
		r.Width += 6
	} else {
		pt.Y -= 3
		r.Height += 6
	}
	if captionBlockedBy(e, r, occupied, p.labels(), p.objects) || m.coversWire(r, p.edges) {
		return false
	}
	for i, q := range e.Route[1:] {
		if i != j && hitsLoopStrip(r, geo.Segment{Start: e.Route[i], End: q}) {
			return false
		}
	}
	return true
}

// A neighboring label can block the only clear position. Keep all
// changes provisional until every label and arrow clears the others.
func (p *loopPlan) alignStraight(pair cellPair, half float64, occupied []geo.Box, horizontal bool) bool {
	trial := *p
	trial.captions = make([]captionMove, 0, len(p.labels()))
	var routes [4]geo.Route
	var calls [4]captionMove
	n, pitch := 0, 2*half+4
	for _, m := range p.captions {
		e := m.edge
		if e == nil || linkPair(e.Src, e.Dst) != pair || len(e.Route) != 2 {
			trial.captions = append(trial.captions, m)
			continue
		}
		_, a := laneCoords(e.Route[0], horizontal)
		_, b := laneCoords(e.Route[1], horizontal)
		if math.Abs(a-b) > laneTolerance {
			trial.captions = append(trial.captions, m)
			continue
		}
		if !m.movable() || n == len(calls) {
			return false
		}
		if horizontal {
			pitch = max(pitch, m.original.Height+1)
		} else {
			pitch = max(pitch, m.original.Width+1)
		}
		calls[n], routes[n] = m, e.Route
		n++
	}
	if n == 0 {
		return false
	}
	// Alternate the text along the gap. Equal route fractions already
	// alternate on a request and response traveling in opposite directions.
	fixed := len(trial.captions)
	place := func(occupied []geo.Box, at float64) bool {
		trial.captions = trial.captions[:fixed]
		for i := 0; i < n; i++ {
			m := &calls[i]
			if !trial.inlineAt(m, 0, occupied, at) {
				return false
			}
			trial.captions = append(trial.captions, *m)
			if i+1 < n && m.edge.Src == calls[i+1].edge.Src {
				at = 1 - at
			}
		}
		for i := 0; i < n; i++ {
			calls[i].apply(calls[i].original)
		}
		return true
	}
	// Keep the paths when the labels fit in the middle or side by side.
	for _, v := range [...]float64{.5, .35, .65, .25, .75} {
		if place(occupied, v) {
			return true
		}
	}
	if !p.canSlide(pair.a) || !p.canSlide(pair.b) {
		return false
	}
	a, b := loopSpan(pair.a.Box, horizontal)
	c, d := loopSpan(pair.b.Box, horizontal)
	top, bottom := loopSpan(p.inner, horizontal)
	lo := max(max(a, c)+half, top+pitch/2)
	hi := min(min(b, d)-half, bottom-pitch/2)
	if hi-lo < (2*half+4)*float64(n-1) {
		return false
	}
	// On a narrow face the arrows may fit even when their labels have
	// to be staggered. Use the full face in that case.
	span := pitch * float64(n-1)
	if span > hi-lo {
		span = hi - lo
		pitch = span / float64(n-1)
	}
	// If the group takes the whole face, all three starts coincide.
	starts := [...]float64{(lo + hi - span) / 2, hi - span, lo}
	for j, start := range starts {
		if j > 0 && span == hi-lo {
			break
		}
		ok := true
		for i := 0; i < n; i++ {
			e := calls[i].edge
			path := parallelPath(e, horizontal, lo, hi, start+float64(float64(i)*pitch), 0, half)
			if path == nil || path.Length() < minimumLinkGap(e, 0, false) {
				ok = false
				break
			}
			e.Route = path
		}
		if ok {
			trial.captions = trial.captions[:fixed]
			for i := 0; i < n; i++ {
				if !trial.fitsLine(calls[i].edge, half) {
					ok = false
					break
				}
			}
		}
		if ok {
			obs := captionObstacles(p.objects, p.edges, p.frame, 0)
			if place(obs, .5) || place(obs, .3) || place(obs, .7) {
				return true
			}
		}
		for i := 0; i < n; i++ {
			calls[i].edge.Route = routes[i]
		}
	}
	return false
}

// An exchanged label must identify its own call. Leave all the other
// segments of a bent path visible, including the return leg.
func (p *loopPlan) clearCall(e *d2graph.Edge, b geo.Box, seg int, side label.Position) bool {
	if seg < 0 || seg+1 >= len(e.Route) {
		return false
	}
	for i, v := range e.Route[1:] {
		if i != seg && hitsLoopStrip(b, geo.Segment{Start: e.Route[i], End: v}) {
			return false
		}
	}
	if side == label.UnlockedMiddle {
		return true
	}
	a, z := e.Route[seg], e.Route[seg+1]
	horizontal := math.Abs(a.Y-z.Y) <= laneTolerance
	if !horizontal && math.Abs(a.X-z.X) > laneTolerance {
		return true
	}
	m := captionMove{edge: e, original: b}
	for _, o := range p.edges {
		if e != o && linkPair(e.Src, e.Dst) == linkPair(o.Src, o.Dst) && p.betweenCalls(&m, a, o, horizontal, false) {
			return false
		}
	}
	return true
}
