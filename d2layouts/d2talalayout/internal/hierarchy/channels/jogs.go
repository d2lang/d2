package channels

import (
	"math"
	"slices"

	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/hierarchy"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/layoutgraph"
	"github.com/d2lang/d2/d2layouts/d2talalayout/internal/limits"
	"github.com/d2lang/d2/lib/geo"
)

// Half an ordinary arrowhead width clears the corner of the face.
const laneInset = layoutgraph.FanCornerInset / 2

// Independently fitted gaps can leave a small step in a long run. The
// two shafts on either side of the step can often share a single lane.
// Its x coordinate must be reachable from both original shafts without
// sweeping a box, terminal or nearby bend.
type corridor struct {
	a, b   geo.Point
	turn   float64
	lo, hi float64
}

func (c *corridor) avoid(r rect, gap float64, wire bool) {
	if r.r+gap <= min(c.a.X, c.b.X) || max(c.a.X, c.b.X) <= r.x-gap {
		return
	}
	for _, q := range [...]geo.Point{c.a, c.b} {
		y0, y1 := min(q.Y, c.turn), max(q.Y, c.turn)
		if r.b+gap <= y0 || r.y-gap >= y1 {
			continue
		}
		switch {
		case q.X <= r.x:
			c.hi = min(c.hi, max(q.X, r.x-gap))
		case q.X >= r.r:
			c.lo = max(c.lo, min(q.X, r.r+gap))
		case wire && r.y == r.b && r.y > y0+gap && r.y < y1-gap:
			// Keep an existing crossing well inside the transverse segment.
			c.lo = max(c.lo, r.x+gap)
			c.hi = min(c.hi, r.r-gap)
		default:
			c.lo = math.Inf(1)
		}
	}
}

// Once full routes and their captions are fixed, try removing steps in
// reverse wire order, giving the more constrained last arrivals first pick.
func (p *plan) trimJogs(routes *routeScene, scene *captionScene, firstLabel int) error {
	localBox := func(r rect) rect {
		return segmentBox(p.local(&geo.Point{X: r.x, Y: r.y}), p.local(&geo.Point{X: r.r, Y: r.b}))
	}
	labels := make([]rect, len(scene.boxes)-firstLabel)
	for i, r := range scene.boxes[firstLabel:] {
		labels[i] = localBox(r)
	}
	// The second pass can use space freed by a neighboring route
	// and a little more of the gap beside an unmarked port.
	for pass := range 2 {
		for i := len(p.wires) - 1; i >= 0; i-- {
			w := &p.wires[i]
			e := w.edge
			if len(e.Points) < 4 || e.MovingIcon.Footprint != 0 || e.HasTableColumn() || !p.canShorten(w) {
				continue
			}
			own := -1
			if e.Label != nil {
				own = w.boxIndex - firstLabel
			}
			pts, err := p.mergeSteps(routes, i, labels, own, pass == 1)
			if err != nil {
				return err
			}
			if len(pts) == len(e.Points) {
				continue
			}
			orig := e.Points
			e.Points = pts
			if e.Label != nil {
				// Only this label can have moved. Roll back its route if
				// there is nowhere to put the label on the shorter path.
				pos, pct := e.Label.Position, e.LabelPercentage
				if err := p.placeCaption(w, scene); err != nil {
					return err
				}
				if w.crowded {
					w.crowded = false
					e.Points = orig
					e.Label.Position, e.LabelPercentage = pos, pct
					continue
				}
				labels[own] = localBox(scene.boxes[w.boxIndex])
			}
			if len(scene.ink) > 0 {
				ink := scene.ink[w.inkIndex : w.inkIndex+len(orig)-1]
				for j, q := range pts[1:] {
					ink[j].rect = wireBox(pts[j], q, e)
				}
				clear(ink[len(pts)-1:])
			}
			routes.lines[i] = p.line(w, routes.lines[i].path[:0])
		}
		if len(p.wires) > shortcutLimit {
			break
		}
	}
	return nil
}

// A turn between parallel, forward-going shafts can disappear if their
// free intervals intersect. Confining the new lane to the original span
// bounds the distance the remaining turns can move.
func (p *plan) mergeSteps(routes *routeScene, i int, labels []rect, own int, retry bool) ([]*geo.Point, error) {
	w := &p.wires[i]
	e := w.edge
	pts := e.Points
	head, tail := w.start, w.end
	if w.reversed {
		head, tail = tail, head
	}
	for k := len(pts) - 4; k >= 0; {
		a, b, c, d := p.local(pts[k]), p.local(pts[k+1]), p.local(pts[k+2]), p.local(pts[k+3])
		if a.X != b.X || b.Y != c.Y || c.X != d.X || (a.Y-b.Y)*(c.Y-d.Y) <= 0 {
			k--
			continue
		}
		if len(routes.lines) > shortcutLimit && math.Abs(b.X-c.X) >= layoutgraph.ConnectedNodeGap {
			k--
			continue
		}
		band := corridor{a: a, b: d, turn: b.Y, lo: min(b.X, c.X), hi: max(b.X, c.X)}
		// For longer turns across a frame, keep a wider margin
		// at the corners. A short step can use the ordinary inset.
		inset := laneInset
		if head.parent != tail.parent && math.Abs(b.X-c.X) >= minShortcutSegment {
			inset = 12
		}
		first, last := k == 0, k+4 == len(pts)
		band.limit(p, head, pts, k-1, a, inset)
		band.limit(p, tail, pts, k+4, d, inset)
		if w.pitch > 0 {
			// A wide marker owns a reserved slot on its face.
			if first && e.HasSourceArrow() {
				band.pin(a.X)
			}
			if last && e.HasTargetArrow() {
				band.pin(d.X)
			}
		}
		if band.lo > band.hi {
			k--
			continue
		}
		if err := p.guard.Add(int64(len(routes.blocks) + len(labels) + routes.points)); err != nil {
			return nil, err
		}
		for _, o := range routes.blocks {
			v := o.body
			// A route passes through its own frames, but only its
			// first and last shafts may touch the endpoint bodies.
			if v != nil {
				if v.encloses(head) && (first || v != head) || v.encloses(tail) && (last || v != tail) {
					continue
				}
			}
			band.avoid(o.rect, laneInset, false)
			if band.lo > band.hi {
				break
			}
		}
		for j, label := range labels {
			if j != own {
				band.avoid(label, 4, false)
			}
		}
		band.avoidLines(routes.lines, i, retry && math.Abs(a.X-d.X) < minShortcutSegment)
		if band.lo > band.hi {
			k--
			continue
		}
		// Prefer moving the shorter shaft. If its destination is
		// blocked, center the new lane in the available interval.
		x := a.X
		if math.Abs(d.Y-b.Y) > math.Abs(a.Y-b.Y) {
			x = d.X
		}
		slideHead := first && !head.node.Shape.IsRectangular()
		slideTail := last && !tail.node.Shape.IsRectangular()
		if slideHead && a.X >= band.lo && a.X <= band.hi {
			x = a.X
		}
		if slideTail && d.X >= band.lo && d.X <= band.hi {
			x = d.X
		}
		if x < band.lo || x > band.hi {
			x = (band.lo + band.hi) / 2
		}
		start, end := p.point(x, a.Y), p.point(x, d.Y)
		if slideHead && x != a.X {
			start = p.clipLane(head, x, a, d.Y, end)
		}
		if slideTail && x != d.X {
			end = p.clipLane(tail, x, d, a.Y, start)
		}
		if start == nil || end == nil {
			k--
			continue
		}
		// Only labeled connections may need to restore the old route.
		if len(pts) == len(e.Points) && e.Label != nil {
			pts = slices.Clone(pts)
		}
		pts[k] = start
		pts[k+3] = end
		pts = slices.Delete(pts, k+1, k+3)
		// Joining two lanes can also straighten an adjacent step.
		if k+3 < len(pts) && *pts[k+1] == *pts[k+2] {
			pts = slices.Delete(pts, k+1, k+3)
		}
		if k > 1 && *pts[k] == *pts[k-1] {
			pts = slices.Delete(pts, k-1, k+1)
		}
		k = min(k, len(pts)-4)
	}
	// A short step next to a side entrance may be trapped between a
	// corner and the next port. Take the exposed side of both boxes
	// after direct lanes have had first choice. Keep all other paths.
	if retry && len(pts) == 5 && len(e.Points) == 5 && len(labels) == 0 && w.pitch == 0 &&
		p.root != nil && p.root.node == nil && head.parent == p.root && tail.parent == p.root &&
		len(head.node.LoopOffsets) == 0 && len(tail.node.LoopOffsets) == 0 {
		c := shortcutSearch{p: p, w: w, i: i, lines: routes.lines, blocks: routes.blocks, best: 5}
		c.side()
		if c.err != nil {
			return nil, c.err
		}
		if c.changed {
			return c.points(), nil
		}
	}
	return pts, nil
}

func (c *corridor) avoidLines(lines []polyline, own int, tight bool) {
	// Check against the entire swept area, even when a box has
	// already narrowed the interval of possible final positions.
	bounds := segmentBox(c.a, c.b)
	for j, o := range lines {
		if c.lo > c.hi {
			return
		}
		gap := minShortcutSegment / 2
		if o.moving {
			gap = layoutgraph.MinRouteNodeClearance
		}
		if j == own || !bounds.hits(o.bounds, max(minShortcutSegment, gap)) {
			continue
		}
		// Keep the full gap at arrowheads. At a bare port there
		// need only be room for one wing and the line itself.
		first, last := minShortcutSegment, minShortcutSegment
		if tight && o.bareFirst {
			first = 12
		}
		if tight && o.bareLast {
			last = 12
		}
		c.avoid(segmentBox(o.first, o.first), first, false)
		c.avoid(segmentBox(o.last, o.last), last, false)
		for _, r := range o.path {
			c.avoid(r, gap, !o.moving)
		}
	}
}

// Respect a terminal's usable face or the direction of the adjacent turn.
func (c *corridor) limit(p *plan, v *cell, pts []*geo.Point, prev int, q geo.Point, inset float64) {
	if prev < 0 || prev >= len(pts) {
		// Loop attachments are reserved on this face. The other
		// end can move to this lane, but this port must not slide.
		if len(v.node.LoopOffsets) > 0 || math.Abs(q.X-v.x) > v.w/2 {
			c.pin(q.X)
			return
		}
		span := max(0, v.w/2-inset)
		c.lo = max(c.lo, v.x-span)
		c.hi = min(c.hi, v.x+span)
		return
	}
	u := p.local(pts[prev])
	if u.Y != q.Y {
		c.pin(q.X)
		return
	}
	// Adjacent short steps can cancel each other only if the
	// shafts they connect continue in the same direction.
	margin := min(minShortcutSegment, math.Abs(u.X-q.X))
	if margin < minShortcutSegment && prev > 0 && prev+1 < len(pts) {
		neighbor := prev - 1
		along := c.b.Y - c.a.Y
		if q == c.b {
			neighbor = prev + 1
			along = -along
		}
		r := p.local(pts[neighbor])
		if r.X == u.X && (q.Y-r.Y)*along > 0 {
			margin = 0
		}
	}
	if u.X < q.X {
		c.lo = max(c.lo, u.X+margin)
	} else {
		c.hi = min(c.hi, u.X-margin)
	}
}

func (c *corridor) pin(x float64) {
	c.lo = max(c.lo, x)
	c.hi = min(c.hi, x)
}

// Larger drawings skip the full shortcut search. Inspect just the short
// steps and avoid preparing an obstacle list when there are none.
func (p *plan) hasShortStep(points int) bool {
	n := 0
	for i := range p.wires {
		pts := p.wires[i].edge.Points
		for j := 1; j+2 < len(pts); j++ {
			a, b := pts[j], pts[j+1]
			if math.Abs(a.X-b.X)+math.Abs(a.Y-b.Y) < layoutgraph.ConnectedNodeGap {
				n++
			}
		}
	}
	return n > 0 && int64(n)*int64(len(p.cells)+points) < limits.MaxEngineWorkUnits/20
}

// Reclip a terminal that slides along a curved or sloped outline.
// Skip steep faces where a small slide shifts the tip more than
// twice as far along the direction of flow.
func (p *plan) clipLane(v *cell, x float64, old geo.Point, other float64, peer *geo.Point) *geo.Point {
	if peer == nil {
		return nil
	}
	face := v.y
	if other > old.Y {
		face += v.h
	}
	pt := hierarchy.ClipToNodeShape(v.node, p.point(x, face), peer)
	t := p.local(pt)
	if t.X != x || math.Abs(t.Y-old.Y) > 2*math.Abs(x-old.X) {
		return nil
	}
	return pt
}
